package media_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/trash"
)

// mortal is the storage of a program that ends at one of its steps: before it does something, right after that, or with half of a
// file written.
type mortal struct {
	media.StorageBackend
	left int
}

func (m *mortal) moment() {
	if m.left--; m.left == 0 {
		runtime.Goexit() // the database rolls back, and nothing else happens any more
	}
}

func (m *mortal) Save(ctx context.Context, path string, r io.Reader) error {
	m.moment()
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if m.left == 1 {
		_ = m.StorageBackend.Save(ctx, path, bytes.NewReader(data[:len(data)/2]))
	}
	m.moment()
	defer m.moment()
	return m.StorageBackend.Save(ctx, path, bytes.NewReader(data))
}

func (m *mortal) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	m.moment()
	file, err := m.StorageBackend.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	defer file.Close() // or it stays open after the end, and Windows cannot delete it
	data, err := io.ReadAll(file)
	return io.NopCloser(bytes.NewReader(data)), err
}

func (m *mortal) Delete(ctx context.Context, path string) error {
	m.moment()
	defer m.moment()
	return m.StorageBackend.Delete(ctx, path)
}

func (m *mortal) Exists(ctx context.Context, path string) (bool, error) {
	m.moment()
	return m.StorageBackend.Exists(ctx, path)
}

// scene is what a crash has left.
type scene struct {
	*testing.T
	moment string
	isLate bool
	store  *media.Store // of the program that runs now
	db     *gorm.DB
	dir    string
	id     uint // of the image
}

// crashes lets the program end at each of the moments of do, one after the other, and looks at what is there. Once the next start has
// looked at the trash bin by then, and once somebody is faster.
func crashes(t *testing.T, prepare func(store *media.Store) (id uint), do func(store *media.Store, db *gorm.DB, id uint) error, look func(s scene)) {
	t.Helper()
	_, db, dir := newTrashStore(t, nil)
	cleancommit.Use(db) // as in gotail.New: the end of a program is a panic for it, and the transaction ends
	for moment, isOver := 1, false; !isOver; moment++ {
		for _, isLate := range []bool{false, true} {
			for _, table := range []string{"gotail_images", "gotail_renditions", "gotail_former_files", "gotail_trash"} {
				if err := db.Exec("DELETE FROM " + table).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := errors.Join(os.RemoveAll(filepath.Join(dir, "images")), os.RemoveAll(filepath.Join(dir, "trash"))); err != nil {
				t.Fatal(err)
			}
			storage := &mortal{StorageBackend: media.NewLocalBackend(dir)}
			store := media.NewStore(db, storage)
			id := prepare(store)
			storage.left = moment
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				if err := do(store, db, id); err != nil {
					t.Errorf("moment %d: %v", moment, err)
				}
				isOver = true
			}()
			<-ended
			s := scene{t, fmt.Sprintf("after a crash at moment %d, late: %v,", moment, isLate), isLate, media.NewStore(db, media.NewLocalBackend(dir)), db, dir, id}
			if !isLate {
				if err := s.store.FinishDeleting(t.Context()); err != nil {
					t.Fatal(err)
				}
				s.isNotOnline()
			}
			look(s)
		}
		if isOver && moment < 5 {
			t.Errorf("there were only %d moments", moment-1)
		}
	}
}

// trashed is the entry of the image, or an empty one.
func (s scene) trashed() (e trash.Entry) {
	s.Helper()
	if err := s.db.Where("kind = ?", trash.Image).Limit(1).Find(&e).Error; err != nil {
		s.Fatal(err)
	}
	return e
}

// isNotOnline fails when the image is in the trash bin and visitors get its file, or a part of it.
func (s scene) isNotOnline() {
	s.Helper()
	if s.trashed().ID == 0 {
		return
	}
	picture := readStored(s.T, s.store.Storage(), keptFile(s.T, s.db, trash.Image, s.id))
	for _, file := range filesIn(s.T, s.dir) {
		if !strings.HasPrefix(file, "trash/") && strings.HasPrefix(picture, readStored(s.T, s.store.Storage(), file)) {
			s.Errorf("%s %s is still online", s.moment, file)
		}
	}
}

// isWhole fails unless the image is in the library, or comes back from the trash bin, with its file, and nothing else is there on the
// next day, besides theirs. It returns where the file is.
func (s scene) isWhole(picture string, theirs ...string) string {
	s.Helper()
	e, ctx := s.trashed(), s.Context()
	if _, err := s.store.GetImage(ctx, s.id); (err == nil) == (e.ID != 0) {
		s.Fatalf("%s the image is in the library: %v, and in the trash bin: %v", s.moment, err == nil, e.ID != 0)
	}
	if e.ID != 0 {
		if err := s.store.Restore(ctx, e.ID); err != nil {
			s.Fatalf("%s it cannot be restored: %v", s.moment, err)
		}
	}
	img, err := s.store.GetImage(ctx, s.id)
	if err != nil || now(s.T, s.store, img.File) != picture {
		s.Fatalf("%s the image is %+v, %v", s.moment, img, err)
	}
	var copies []string
	var left int64
	err = errors.Join(s.db.Model(&trash.Entry{}).Where("1 = 1").Update("deleted_at", time.Now().UTC().AddDate(0, 0, -1)).Error,
		s.db.Model(&media.StoredRendition{}).Pluck("file", &copies).Error)
	if err := errors.Join(err, s.store.FinishDeleting(ctx), s.db.Model(&trash.Entry{}).Count(&left).Error); err != nil {
		s.Fatal(err)
	}
	files, want := filesIn(s.T, s.dir), slices.Concat(theirs, []string{img.File})
	for _, file := range files { // the copies are made again when somebody wants them
		if !slices.Contains(want, file) && slices.Contains(copies, file) {
			want = append(want, file)
		}
	}
	if slices.Sort(want); !slices.Equal(files, want) || left > 0 {
		s.Errorf("%s there are %q, want %q, and %d entries in the trash", s.moment, files, want, left)
	}
	if rd, err := s.store.MakeRendition(ctx, s.id, "width-20"); err != nil || len(readStored(s.T, s.store.Storage(), rd.File)) == 0 {
		s.Errorf("%s there is no copy: %+v, %v", s.moment, rd, err)
	}
	return img.File
}

func TestFinishDeletingLeavesTheFilesOfOthersAlone(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, bytes.NewReader(makeJPEG(t, 80, 40)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := store.UploadDocument(ctx, media.Document{Title: "Menu", DownloadFilename: "menu.txt"}, strings.NewReader("Fish"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	thumb, err := store.Thumbnail(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := store.UploadDocument(ctx, media.Document{Title: "Lost", DownloadFilename: "lost.txt"}, strings.NewReader("own"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.DeleteDocument(ctx, lost.ID), os.Remove(filepath.Join(dir, keptFile(t, db, trash.Document, lost.ID)))); err != nil {
		t.Fatal(err)
	}
	// The project has put these there itself: files, and rows of a picture that has never been in the library. Lost may be back, if
	// this is an old copy of the database that somebody looks at beside the site.
	for _, path := range []string{doc.File, lost.File, "documents/own.pdf", "images/original/own.jpg", "images/renditions/own.jpg", "trash/own.jpg"} {
		if err := store.Storage().Save(ctx, path, strings.NewReader("own")); err != nil {
			t.Fatal(err)
		}
	}
	gone := []media.StoredRendition{{ImageID: 99, FilterSpec: "a", File: img.File}, {ImageID: 99, FilterSpec: "b", File: thumb.File}}
	if err := db.Create(&gone).Error; err != nil {
		t.Fatal(err)
	}
	before := filesIn(t, dir)
	if err := store.FinishDeleting(ctx); err != nil {
		t.Fatal(err)
	}
	if after := filesIn(t, dir); !slices.Equal(after, before) {
		t.Errorf("the files were\n%q\nand are\n%q", before, after)
	}
	var rows int64
	if err := db.Model(&media.StoredRendition{}).Count(&rows).Error; err != nil || rows != 1 {
		t.Errorf("there are %d rows of copies, %v, want the thumbnail", rows, err)
	}
}

func TestACrashLeavesNothingOnlineThatIsInTheTrash(t *testing.T) {
	const address, theirs = "images/original/quay.jpg", "a file of the project"
	picture, ctx := string(makeJPEG(t, 80, 40)), context.Background()
	upload := func(store *media.Store) uint {
		img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, strings.NewReader(picture))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.MakeRendition(ctx, img.ID, "width-20"); err != nil {
			t.Fatal(err)
		}
		return img.ID
	}
	// trashed is an image in the trash bin, and a file at its old address.
	trashed := func(file string) func(store *media.Store) uint {
		return func(store *media.Store) uint {
			id := upload(store)
			err := store.Delete(ctx, id)
			if err == nil && file != "" {
				err = store.Storage().Save(ctx, address, strings.NewReader(file))
			}
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
	}
	restore := func(store *media.Store, db *gorm.DB, _ uint) error {
		var e trash.Entry
		return errors.Join(db.Take(&e).Error, store.Restore(ctx, e.ID))
	}
	t.Run("while it is deleted", func(t *testing.T) {
		crashes(t, upload, func(store *media.Store, _ *gorm.DB, id uint) error { return store.Delete(ctx, id) }, func(s scene) {
			if at := s.isWhole(picture); at != address {
				s.Errorf("%s the image is at %s", s.moment, at)
			}
		})
	})
	t.Run("while it is restored", func(t *testing.T) {
		crashes(t, trashed(""), restore, func(s scene) {
			if err := s.store.Settle(ctx); err != nil {
				t.Fatal(err)
			}
			if at := s.isWhole(picture); at != address {
				s.Errorf("%s the image is at %s", s.moment, at)
			}
		})
	})
	t.Run("while it is restored and the project has its address", func(t *testing.T) {
		crashes(t, trashed(theirs), restore, func(s scene) {
			if err := s.store.Settle(ctx); err != nil {
				t.Fatal(err)
			}
			s.isWhole(picture, address)
			if got := readStored(t, s.store.Storage(), address); got != theirs {
				s.Errorf("%s the file of the project has %q", s.moment, got)
			}
		})
	})
	empty := func(store *media.Store, db *gorm.DB, _ uint) error {
		_, err := emptyTrash(ctx, store, db)
		return err
	}
	isGone := func(s scene) {
		var former int64
		err := errors.Join(empty(s.store, s.db, 0), s.store.FinishDeleting(ctx), s.db.Model(&media.FormerFile{}).Count(&former).Error)
		if err != nil || len(filesIn(t, s.dir)) > 0 || s.trashed().ID != 0 || former > 0 {
			s.Errorf("%s it cannot be deleted: %v, there are %q, and %d former files", s.moment, err, filesIn(t, s.dir), former)
		}
	}
	t.Run("while it is deleted for good", func(t *testing.T) { crashes(t, trashed(picture), empty, isGone) })
	t.Run("while several are deleted for good", func(t *testing.T) {
		two := func(store *media.Store) uint {
			trashed("")(store)
			return trashed("")(store)
		}
		crashes(t, two, empty, isGone)
	})
}
