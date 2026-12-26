package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

func newTrashStore(t *testing.T, around func(media.StorageBackend) media.StorageBackend) (*media.Store, *gorm.DB, string) {
	t.Helper()
	trash.UseDefault(true)
	t.Cleanup(func() { trash.UseDefault(false) })
	dir, db := t.TempDir(), testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{}, &trash.Entry{})
	var storage media.StorageBackend = media.NewLocalBackend(dir)
	if around != nil {
		storage = around(storage)
	}
	return media.NewStore(db, storage), db, dir
}

// filesIn lists the stored files, with a star for the random name of one in the trash.
func filesIn(t *testing.T, dir string) (files []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			if rel = filepath.ToSlash(rel); strings.HasPrefix(rel, "trash/") {
				rel = "trash/*" + filepath.Ext(rel)
			}
			files = append(files, rel)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func lastTrashed(t *testing.T, db *gorm.DB) *trash.Entry {
	t.Helper()
	var e trash.Entry
	if err := db.Order("id DESC").Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	return &e
}

func TestAnImageGoesToTheTrashAndComesBack(t *testing.T) {
	defer hooks.Reset()
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay", AltText: "The quay", OriginalFilename: "quay.jpg", UploadedBy: 4}, bytes.NewReader(makeJPEG(t, 80, 40)))
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.GetImage(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"trash/*.jpg"}) {
		t.Errorf("the files are %q", files)
	}
	if _, err := store.GetImage(ctx, img.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("the image is still there: %v", err)
	}
	e := lastTrashed(t, db)
	if e.Kind != trash.Image || e.ObjectID != img.ID || e.Title != "Quay" || !media.InTrash(e.File) {
		t.Errorf("the trash has %+v", e)
	}

	var heard []string
	hooks.AfterSave(func(_ context.Context, i *media.Image) error { heard = append(heard, i.Title); return nil })
	if err := store.Restore(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	after, err := store.GetImage(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !after.CreatedAt.Equal(before.CreatedAt) || after.File != before.File || after.AltText != "The quay" || after.UploadedBy != 4 || after.Width != 80 {
		t.Errorf("the image was %+v and is %+v", before, after)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"images/original/quay.jpg"}) {
		t.Errorf("the files are %q", files)
	}
	if !slices.Equal(heard, []string{"Quay"}) {
		t.Errorf("AfterSave has heard of %q", heard)
	}
	if _, err := store.Thumbnail(ctx, img.ID); err != nil {
		t.Errorf("no new thumbnail: %v", err)
	}
	if err := store.Restore(ctx, e.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("restoring it again: %v", err)
	}
}

// A browser keeps a file for a while, and would show the old picture at the address of the new one.
func TestANewFileNeverHasTheAddressOfOneInTheTrash(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := context.Background()
	upload := func(title string, picture []byte) (id uint, files []string) {
		t.Helper()
		img, err := store.UploadImage(ctx, media.Image{Title: title, OriginalFilename: "poster.jpg"}, bytes.NewReader(picture))
		if err != nil {
			t.Fatal(err)
		}
		thumb, err := store.Thumbnail(ctx, img.ID)
		if err != nil {
			t.Fatal(err)
		}
		return img.ID, []string{img.File, thumb.File}
	}
	for _, title := range []string{"poster", strings.Repeat("a long title ", 20)} {
		old, before := upload(title, makeJPEG(t, 80, 40))
		if err := store.Delete(ctx, old); err != nil {
			t.Fatal(err)
		}
		if _, now := upload(title, differentJPEG(t, 80, 40)); now[0] == before[0] || now[1] == before[1] {
			t.Errorf("the new image is at %q, the old one was at %q", now, before)
		}
		if err := store.Restore(ctx, lastTrashed(t, db).ID); err != nil {
			t.Fatal(err)
		}
		if img, err := store.GetImage(ctx, old); err != nil || img.File != before[0] {
			t.Errorf("the restored image is %+v, %v, want it at %s", img, err, before[0])
		}
	}
}

func TestARestoredFileLeavesTheOneWithItsNameAlone(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := context.Background()
	doc, err := store.UploadDocument(ctx, media.Document{Title: "old", DownloadFilename: "report.txt"}, strings.NewReader("old"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Storage().Save(ctx, doc.File, strings.NewReader("new")); err != nil { // by code of the project
		t.Fatal(err)
	}
	if err := store.Restore(ctx, lastTrashed(t, db).ID); err != nil {
		t.Fatal(err)
	}
	restored, err := store.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{restored.File: "old", doc.File: "new"} {
		if got := readStored(t, store.Storage(), file); got != want {
			t.Errorf("%s holds %q, want %q", file, got, want)
		}
	}
}

func TestAnImageWhoseFileIsLostCanBeDeleted(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, img.File)); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Restore(ctx, lastTrashed(t, db).ID); err != nil {
		t.Error(err)
	}
}

func TestSeveralPeopleAtTheSameImage(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, bytes.NewReader(makeJPEG(t, 80, 40)))
	if err != nil {
		t.Fatal(err)
	}
	once := func(what string, do func() error) {
		t.Helper()
		var done atomic.Int32
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if err := do(); err == nil {
					done.Add(1)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Errorf("%s: %v", what, err)
				}
			})
		}
		wg.Wait()
		if n := done.Load(); n != 1 {
			t.Errorf("%s worked %d times", what, n)
		}
	}
	for range 5 {
		once("deleting", func() error { return store.Delete(ctx, img.ID) })
		e := lastTrashed(t, db)
		if there, err := store.Storage().Exists(ctx, e.File); !there || err != nil {
			t.Fatalf("the trash has no file, %v", err)
		}
		once("restoring", func() error { return store.Restore(ctx, e.ID) })
		stored, err := store.GetImage(ctx, img.ID)
		if err != nil {
			t.Fatal(err)
		}
		if there, err := store.Storage().Exists(ctx, stored.File); !there || err != nil {
			t.Fatalf("the image has no file, %v", err)
		}
	}
}

type fullStorage struct{ media.StorageBackend }

func (s fullStorage) Save(ctx context.Context, path string, r io.Reader) error {
	if media.InTrash(path) {
		return errors.New("disk is full")
	}
	return s.StorageBackend.Save(ctx, path, r)
}

func TestNothingIsDeletedThatTheTrashCannotTake(t *testing.T) {
	store, _, _ := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return fullStorage{b} })
	ctx := context.Background()
	doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err == nil || !strings.Contains(err.Error(), "disk is full") {
		t.Errorf("the error is %v", err)
	}
	if stored, err := store.GetDocument(ctx, doc.ID); err != nil || readStored(t, store.Storage(), stored.File) != "a" {
		t.Errorf("the document is %+v, %v", stored, err)
	}
}

func TestInTrash(t *testing.T) {
	for path, want := range map[string]bool{
		"trash/a.jpg": true, "/trash/a.jpg": true, "Trash/a.jpg": true, `trash\a.jpg`: true, "./trash/a.jpg": true, "images//../trash/a.jpg": true, " trash/a": true,
		"trash./a.jpg": true, "trash. ./a.jpg": true, "trash::$INDEX_ALLOCATION/a.jpg": true, "x/../trash./a": true,
		"images/original/trash.jpg": false, "documents/trash/a.pdf": false, "trash.jpg": false, "trashy/a": false, "trash": false, "": false,
	} {
		if got := media.InTrash(path); got != want {
			t.Errorf("InTrash(%q) = %v", path, got)
		}
	}
}
