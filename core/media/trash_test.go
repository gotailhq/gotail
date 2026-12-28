package media_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/internal/logs"
	"gotail.org/internal/refusal"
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

// A crash can leave such an entry while the trash bin is emptied: the file goes first.
func TestAnEntryWhoseFileIsGoneSaysSo(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	e := lastTrashed(t, db)
	if err := os.Remove(filepath.Join(dir, e.File)); err != nil {
		t.Fatal(err)
	}
	var refused *refusal.Error
	if err := store.Restore(ctx, e.ID); !errors.As(err, &refused) || err.Error() != "This cannot be restored: its file is gone." {
		t.Errorf("restoring it: %v", err)
	}
	if lastTrashed(t, db).ID != e.ID {
		t.Error("the entry is gone, too")
	}
	if n, err := trash.Empty(ctx, db, store.DeleteTrashed, func(q *gorm.DB) *gorm.DB { return q.Where("1 = 1") }); n != 1 || err != nil {
		t.Errorf("deleting it for good: %d, %v", n, err)
	}
}

func TestSeveralPeopleAtTheSameImage(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, bytes.NewReader(makeJPEG(t, 80, 40)))
	if err != nil {
		t.Fatal(err)
	}
	other := store // the claims of one program do on SQLite what rows do on PostgreSQL for several
	if db.Dialector.Name() == "postgres" {
		other = media.NewStore(db, store.Storage())
	}
	once := func(what string, do func(store *media.Store) error) {
		t.Helper()
		var done atomic.Int32
		var wg sync.WaitGroup
		for _, by := range []*media.Store{store, other, store, other} {
			wg.Go(func() {
				if err := do(by); err == nil {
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
	over, isOver := context.WithCancel(ctx)
	var starting sync.WaitGroup
	defer starting.Wait()
	defer isOver()
	starting.Go(func() {
		for over.Err() == nil {
			if _, err := other.FinishDeleting(ctx); err != nil {
				t.Errorf("another server starts: %v", err)
			}
		}
	})
	for range 5 {
		once("deleting", func(store *media.Store) error { return store.Delete(ctx, img.ID) })
		e := lastTrashed(t, db)
		if there, err := store.Storage().Exists(ctx, e.File); !there || err != nil {
			t.Fatalf("the trash has no file, %v", err)
		}
		once("restoring", func(store *media.Store) error { return store.Restore(ctx, e.ID) })
		stored, err := store.GetImage(ctx, img.ID)
		if err != nil {
			t.Fatal(err)
		}
		if there, err := store.Storage().Exists(ctx, stored.File); !there || err != nil || stored.File != img.File {
			t.Fatalf("the image was at %s and is at %s, its file is there: %v, %v", img.File, stored.File, there, err)
		}
	}
}

// The code of a project may have made two rows for one file.
func TestAFileOfTwoDocumentsStaysAndIsInTheTrashAsWell(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := context.Background()
	first, err := store.UploadDocument(ctx, media.Document{Title: "first", DownloadFilename: "a.txt"}, strings.NewReader("both"))
	if err != nil {
		t.Fatal(err)
	}
	second := media.Document{Title: "second", File: first.File}
	if err := store.SaveDocument(ctx, &second); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishDeleting(ctx); err != nil || readStored(t, store.Storage(), second.File) != "both" {
		t.Errorf("the other document has lost its file, %v", err)
	}
	if err := errors.Join(store.DeleteDocument(ctx, second.ID), store.Restore(ctx, lastTrashed(t, db).ID-1)); err != nil {
		t.Fatal(err)
	}
	if restored, err := store.GetDocument(ctx, first.ID); err != nil || readStored(t, store.Storage(), restored.File) != "both" {
		t.Errorf("the first document is %+v, %v", restored, err)
	}
}

// failingStorage does not always answer, and sometimes only after it has done what it should.
type failingStorage struct {
	media.StorageBackend
	fails func() error
}

func (s failingStorage) Save(ctx context.Context, path string, r io.Reader) error {
	if err := s.fails(); err != nil {
		return err
	}
	return errors.Join(s.StorageBackend.Save(ctx, path, r), s.fails())
}

func (s failingStorage) Delete(ctx context.Context, path string) error {
	if err := s.fails(); err != nil {
		return err
	}
	return errors.Join(s.StorageBackend.Delete(ctx, path), s.fails())
}

func (s failingStorage) Exists(ctx context.Context, path string) (bool, error) {
	if err := s.fails(); err != nil {
		return false, err
	}
	return s.StorageBackend.Exists(ctx, path)
}

func TestNoFileIsLostWhileTheStorageOrTheDatabaseFails(t *testing.T) {
	logs.UseDefault(slog.New(slog.DiscardHandler))
	defer logs.UseDefault(nil)
	var isBad atomic.Bool
	var db *gorm.DB
	fails := func() error {
		if !isBad.Load() || rand.IntN(12) > 0 {
			return nil
		}
		if db.Dialector.Name() == "postgres" && rand.IntN(3) == 0 { // it ends all connections, and the storage works
			db.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()")
			return nil
		}
		return errors.New("the storage does not answer")
	}
	store, opened, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return failingStorage{b, fails} })
	db = opened
	ctx, picture := context.Background(), makeJPEG(t, 80, 40)
	img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	isBad.Store(true)
	var people sync.WaitGroup
	for range 5 {
		people.Go(func() {
			for range 50 {
				_ = store.Delete(ctx, img.ID)
				var e trash.Entry
				if db.Where("kind = ?", trash.Image).Limit(1).Find(&e); e.ID != 0 {
					_ = store.Restore(ctx, e.ID)
				}
				if rand.IntN(4) == 0 {
					_, _ = store.FinishDeleting(ctx)
				}
			}
		})
	}
	people.Wait()
	isBad.Store(false)
	for range 5 {
		db.Exec("SELECT 1") // the first one on a connection that has ended fails
	}
	scene{t, "in the end", store, db, dir, img.ID}.isWhole(string(picture))
}

type fullStorage struct{ media.StorageBackend }

func (s fullStorage) Save(ctx context.Context, path string, r io.Reader) error {
	if media.InTrash(path) {
		return errors.New("disk is full")
	}
	return s.StorageBackend.Save(ctx, path, r)
}

func TestNothingIsDeletedThatTheTrashCannotTake(t *testing.T) {
	whole := func(b media.StorageBackend) media.StorageBackend { return b }
	full := func(b media.StorageBackend) media.StorageBackend { return fullStorage{b} }
	for _, c := range []struct {
		name, menus, want string // menus is what happens to the rows of the project
		storage           func(media.StorageBackend) media.StorageBackend
	}{
		{"the storage is full", "SET NULL", "disk is full", full},
		{"a menu needs it", "RESTRICT", "foreign key", whole},
	} {
		t.Run(c.name, func(t *testing.T) {
			store, db, dir := newTrashStore(t, c.storage)
			ctx := context.Background()
			doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
			if err != nil {
				t.Fatal(err)
			}
			if db.Dialector.Name() == "sqlite" {
				pool, _ := db.DB()
				pool.SetMaxOpenConns(1) // the next line is for one connection
				db.Exec("PRAGMA foreign_keys = ON")
			}
			for _, sql := range []string{"CREATE TABLE menus (document_id bigint REFERENCES gotail_documents (id) ON DELETE " + c.menus + ")", fmt.Sprintf("INSERT INTO menus VALUES (%d)", doc.ID)} {
				if err := db.Exec(sql).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := store.DeleteDocument(ctx, doc.ID); err == nil || !strings.Contains(strings.ToLower(err.Error()), c.want) {
				t.Errorf("the error is %v", err)
			}
			if stored, err := store.GetDocument(ctx, doc.ID); err != nil || readStored(t, store.Storage(), stored.File) != "a" {
				t.Errorf("the document is %+v, %v", stored, err)
			}
			var menus, trashed int64
			err = errors.Join(db.Table("menus").Where("document_id = ?", doc.ID).Count(&menus).Error, db.Model(&trash.Entry{}).Count(&trashed).Error)
			if files := filesIn(t, dir); err != nil || menus != 1 || trashed != 0 || len(files) != 1 {
				t.Errorf("%d menus have it, the trash has %d entries, and the files are %q, %v", menus, trashed, files, err)
			}
		})
	}
}

func TestAFileStaysInTheTrashWhenItsRowCannotComeBack(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	if err := db.Exec("CREATE UNIQUE INDEX one_title ON gotail_documents (title)").Error; err != nil {
		t.Fatal(err)
	}
	upload := func(name string) *media.Document {
		t.Helper()
		doc, err := store.UploadDocument(ctx, media.Document{Title: "Menu", DownloadFilename: name}, strings.NewReader(name))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if err := store.DeleteDocument(ctx, upload("old.txt").ID); err != nil {
		t.Fatal(err)
	}
	e, now := lastTrashed(t, db), upload("new.txt")
	if err := store.Restore(ctx, e.ID); err == nil {
		t.Error("two documents have the same title")
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"documents/new.txt", "trash/*.txt"}) {
		t.Errorf("the files are %q", files)
	}
	if err := errors.Join(store.DeleteDocument(ctx, now.ID), store.Restore(ctx, e.ID)); err != nil {
		t.Fatal(err)
	}
	if doc, err := store.GetDocument(ctx, e.ObjectID); err != nil || doc.File != "documents/old.txt" || readStored(t, store.Storage(), doc.File) != "old.txt" {
		t.Errorf("the document is %+v, %v", doc, err)
	}
}

// On a full disk there is no room for a second copy, and deleting is how people make some.
func TestOnTheDiskAFileIsMovedToTheTrashAndNotCopied(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC) // a copy would be new
	if err := os.Chtimes(filepath.Join(dir, doc.File), old, old); err != nil {
		t.Fatal(err)
	}
	isMoved := func(path string) {
		t.Helper()
		if info, err := os.Stat(filepath.Join(dir, path)); err != nil || !info.ModTime().Equal(old) {
			t.Errorf("%s is a copy, or it is not there: %v", path, err)
		}
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	e := lastTrashed(t, db)
	isMoved(e.File)
	if err := store.Restore(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	isMoved(doc.File)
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
