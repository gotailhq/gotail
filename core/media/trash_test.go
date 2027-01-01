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
	dir, db := t.TempDir(), testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{}, &trash.Entry{})
	var storage media.StorageBackend = media.NewLocalBackend(dir)
	if around != nil {
		storage = around(storage)
	}
	return media.NewStore(db, storage), db, dir
}

// anotherProgram has the same database, and not the files.
func anotherProgram(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	foreign, err := gorm.Open(db.Dialector, &gorm.Config{Logger: db.Logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := foreign.DB(); err == nil {
			_ = pool.Close()
		}
	})
	return foreign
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

// keptFile is where the file of something is that is in the trash bin.
func keptFile(t *testing.T, db *gorm.DB, kind string, id uint) string {
	t.Helper()
	var f media.FormerFile
	if err := db.Where("kind = ? AND object_id = ? AND is_deleted", kind, id).Take(&f).Error; err != nil || !f.IsKept || f.IsOnline || !media.InTrash(f.Kept) {
		t.Fatalf("the file of %s %d is not in the trash bin: %+v, %v", kind, id, f, err)
	}
	return f.Kept
}

func emptyTrash(ctx context.Context, store *media.Store, db *gorm.DB) (int64, error) {
	everything := func(q *gorm.DB) *gorm.DB { return q }
	return trash.Empty(ctx, db, everything, store.DeleteTrashed)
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
	if files := filesIn(t, dir); !slices.Equal(files, []string{"trash/*", "trash/*.webp"}) {
		t.Errorf("the files are %q", files)
	}
	if _, err := store.GetImage(ctx, img.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("the image is still there: %v", err)
	}
	e := lastTrashed(t, db)
	if e.Kind != trash.Image || e.ObjectID != img.ID || e.Title != "Quay" {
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
	if !after.CreatedAt.Equal(before.CreatedAt) || !after.UpdatedAt.Equal(before.UpdatedAt) || after.File != before.File || after.AltText != "The quay" || after.UploadedBy != 4 || after.Width != 80 {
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

// A newsletter has the address of a small copy, and somebody restores the picture on the next day.
func TestTheAddressOfACopyWorksAgainWhenTheImageIsBack(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := t.Context()
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	var addresses []string
	for i := range 2 {
		if i > 0 { // it gets another file
			img.Upload = bytes.NewReader(rampPNG(t, 60, 20))
			if err := db.Save(&img).Error; err != nil {
				t.Fatal(err)
			}
		}
		rd, err := store.MakeRendition(ctx, img.ID, "width-20")
		if err != nil {
			t.Fatal(err)
		}
		addresses = append(addresses, rd.File)
	}
	if err := db.Delete(&img).Error; err != nil {
		t.Fatal(err)
	}
	left := media.StoredRendition{ImageID: img.ID, FilterSpec: "width-30", File: "images/renditions/left.png"} // by a crash
	if err := errors.Join(db.Create(&left).Error, store.Storage().Save(ctx, left.File, strings.NewReader("a picture")), store.FinishDeleting(ctx)); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, dir); slices.ContainsFunc(files, func(f string) bool { return !strings.HasPrefix(f, "trash/") }) {
		t.Errorf("there are %q", files)
	}
	if err := db.Unscoped().Model(&img).Update("deleted_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if got := now(t, store, address); !strings.HasPrefix(got, "\x89PNG") {
			t.Errorf("%s leads to %q", address, got)
		}
	}
	var copies int64
	err := errors.Join(db.Unscoped().Delete(&img).Error, db.Model(&media.StoredRendition{}).Count(&copies).Error)
	if files := filesIn(t, dir); err != nil || copies != 0 || len(files) != 0 {
		t.Errorf("after it is gone for good: %v, %d copies and %q", err, copies, files)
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
	if err := os.Remove(filepath.Join(dir, keptFile(t, db, trash.Document, doc.ID))); err != nil {
		t.Fatal(err)
	}
	var refused *refusal.Error
	if err := store.Restore(ctx, e.ID); !errors.As(err, &refused) || err.Error() != "This cannot be restored: its file is gone." {
		t.Errorf("restoring it: %v", err)
	}
	if lastTrashed(t, db).ID != e.ID {
		t.Error("the entry is gone, too")
	}
	if n, err := emptyTrash(ctx, store, db); n != 1 || err != nil {
		t.Errorf("deleting it for good: %d, %v", n, err)
	}
}

// The project has deleted a row with SQL of its own, or has a model with another table now.
func TestAnEntryWithoutItsRowLeavesTheTrashBin(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	documents := []media.Document{{Title: "a", Upload: strings.NewReader("a")}, {Title: "b", Upload: strings.NewReader("b")}}
	if err := errors.Join(db.Create(&documents).Error, db.Delete(&documents).Error, db.Exec("DELETE FROM gotail_documents WHERE id = ?", documents[0].ID).Error); err != nil {
		t.Fatal(err)
	}
	if n, err := emptyTrash(t.Context(), store, db); n != 2 || err != nil || len(binOf(t, db)) != 0 {
		t.Errorf("%d are gone, %v, and the trash bin has %q", n, err, binOf(t, db))
	}
	if err := store.FinishDeleting(t.Context()); err != nil || len(filesIn(t, dir)) != 0 {
		t.Errorf("there are %q, %v", filesIn(t, dir), err)
	}
}

// The disk has broken, and somebody puts the folder of yesterday in place. The database is that of today.
func TestAFolderFromABackup(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	deleted, replaced := media.Image{Title: "Quay", Upload: strings.NewReader(a)}, media.Image{Title: "Mole", Upload: strings.NewReader(b)}
	if err := errors.Join(db.Create(&deleted).Error, db.Create(&replaced).Error); err != nil {
		t.Fatal(err)
	}
	yesterday, was := filepath.Join(t.TempDir(), "backup"), replaced.File
	if err := os.CopyFS(yesterday, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	replaced.Upload = strings.NewReader(a)
	if err := errors.Join(db.Delete(&deleted).Error, db.Save(&replaced).Error, os.RemoveAll(dir), os.CopyFS(dir, os.DirFS(yesterday)), store.FinishDeleting(t.Context())); err != nil {
		t.Fatal(err)
	}
	if err := db.Unscoped().Model(&deleted).Update("deleted_at", nil).Error; err != nil || readStored(t, store.Storage(), deleted.File) != a {
		t.Errorf("the deleted image does not come back: %v", err)
	}
	former, err := store.FormerFiles(t.Context(), "image", replaced.ID)
	if err != nil || len(former) != 1 {
		t.Fatal(former, err)
	}
	if err := store.UseAgain(t.Context(), former[0].ID); err != nil || storedImage(t, db, replaced.ID).File != was || readStored(t, store.Storage(), was) != b {
		t.Errorf("the replaced one has not its old file: %+v, %v", storedImage(t, db, replaced.ID), err)
	}
	if rows := formerRows(t, db); len(rows) != 1 || rows[0].IsKept || rows[0].IsOnline {
		t.Errorf("there are %+v", rows)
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
	isBusy := func(err error) bool { return err != nil && strings.Contains(err.Error(), "SQLITE_BUSY") } // after five seconds, on a busy computer
	once := func(what string, do func(store *media.Store) error) {
		t.Helper()
		var done atomic.Int32
		var wg sync.WaitGroup
		for _, by := range []*media.Store{store, other, store, other} {
			wg.Go(func() {
				err := do(by)
				for isBusy(err) {
					err = do(by)
				}
				if err == nil {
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
			if err := other.FinishDeleting(ctx); err != nil && !isBusy(err) {
				t.Errorf("another server starts: %v", err)
			}
		}
	})
	for range 5 {
		once("deleting", func(store *media.Store) error { return store.Delete(ctx, img.ID) })
		e := lastTrashed(t, db)
		if there, err := store.Storage().Exists(ctx, keptFile(t, db, trash.Image, img.ID)); !there || err != nil {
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
	if err := db.Save(&second).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishDeleting(ctx); err != nil || readStored(t, store.Storage(), second.File) != "both" {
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
					_ = store.FinishDeleting(ctx)
				}
			}
		})
	}
	people.Wait()
	isBad.Store(false)
	for range 5 {
		db.Exec("SELECT 1") // the first one on a connection that has ended fails
	}
	scene{t, "in the end", false, store, db, dir, img.ID}.isWhole(string(picture))
}

type fullStorage struct {
	media.StorageBackend
	isFull *bool
}

func (s fullStorage) Save(ctx context.Context, path string, r io.Reader) error {
	if *s.isFull && media.InTrash(path) {
		return errors.New("disk is full")
	}
	return s.StorageBackend.Save(ctx, path, r)
}

// The storage may be full, or nobody may write there for a while.
func TestAFileFollowsWhenTheStorageTakesItAgain(t *testing.T) {
	var log strings.Builder
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer logs.UseDefault(nil)
	isFull := true
	store, db, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return fullStorage{b, &isFull} })
	ctx := context.Background()
	doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil || !strings.Contains(log.String(), "disk is full") {
		t.Fatalf("%v, and the log says %q", err, log.String())
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"documents/a.txt"}) {
		t.Errorf("the files are %q", files)
	}
	if err := store.Settle(ctx); err == nil {
		t.Error("nobody says that the storage is still full")
	}
	isFull = false
	if err := store.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"trash/*"}) || readStored(t, store.Storage(), keptFile(t, db, trash.Document, doc.ID)) != "a" {
		t.Errorf("the files are %q", files)
	}
}

// fleetingStorage has just lost the copy of a picture that somebody wants to read.
type fleetingStorage struct{ media.StorageBackend }

func (s fleetingStorage) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	if strings.HasPrefix(path, "images/renditions/") {
		if err := s.Delete(ctx, path); err != nil {
			return nil, err
		}
	}
	return s.StorageBackend.Get(ctx, path)
}

// Whoever replaces a file at the same moment deletes the thumbnail, and that keeps no image online.
func TestAnImageGoesOfflineWithoutItsThumbnail(t *testing.T) {
	store, db, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return fleetingStorage{b} })
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), img.ID); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"trash/*"}) {
		t.Errorf("the files are %q", files)
	}
}

// A table of the project may refer to a file, and not let it go.
func TestTheProjectKeepsItsRowsWhileAFileIsInTheTrash(t *testing.T) {
	for _, onDelete := range []string{"SET NULL", "RESTRICT"} {
		store, db, dir := newTrashStore(t, nil)
		ctx := context.Background()
		doc, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
		if err != nil {
			t.Fatal(err)
		}
		others := []media.Document{{Title: "b", Upload: strings.NewReader("b")}, {Title: "c", Upload: strings.NewReader("c")}}
		if err := errors.Join(db.Create(&others).Error, db.Delete(&others).Error); err != nil {
			t.Fatal(err)
		}
		testutil.KeepForeignKeys(t, db)
		for _, sql := range []string{"CREATE TABLE menus (document_id bigint REFERENCES gotail_documents (id) ON DELETE " + onDelete + ")", fmt.Sprintf("INSERT INTO menus VALUES (%d)", doc.ID)} {
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(err)
			}
		}
		menus := func() (n int64) {
			t.Helper()
			if err := db.Table("menus").Where("document_id = ?", doc.ID).Count(&n).Error; err != nil {
				t.Fatal(err)
			}
			return n
		}
		if err := store.DeleteDocument(ctx, doc.ID); err != nil || menus() != 1 {
			t.Errorf("%s: %d menus have it in the trash bin, %v", onDelete, menus(), err)
		}
		e := lastTrashed(t, db)
		n, err := emptyTrash(ctx, store, db)
		if onDelete == "SET NULL" {
			if n != 3 || err != nil || menus() != 0 || len(filesIn(t, dir)) != 0 {
				t.Errorf("it is gone for good: %d, %v, %d menus have it, and the files are %q", n, err, menus(), filesIn(t, dir))
			}
			continue
		}
		var kept *trash.Kept
		if n != 2 || !slices.Equal(binOf(t, db), []string{"document a"}) || !errors.As(err, &kept) || kept.Title != "a" || !strings.Contains(strings.ToLower(err.Error()), "foreign key") || menus() != 1 {
			t.Errorf("the error is %v, and %d menus have it", err, menus())
		}
		if err := store.Restore(ctx, e.ID); err != nil || readStored(t, store.Storage(), doc.File) != "a" || !slices.Equal(filesIn(t, dir), []string{"documents/a.txt"}) {
			t.Errorf("it cannot come back: %v, the files are %q", err, filesIn(t, dir))
		}
	}
}

// Everything that belongs to them goes along: the files of today and from before, and all sizes that a page has shown.
func TestManyFilesLeaveTheTrashBinAtOnce(t *testing.T) {
	defer hooks.Reset()
	store, db, dir := newTrashStore(t, nil)
	var images []media.Image
	var documents []media.Document
	for i := range 12 {
		images = append(images, media.Image{Title: fmt.Sprint("Quay ", i), Upload: bytes.NewReader(rampPNG(t, 20+i, 10))})
		documents = append(documents, media.Document{Title: fmt.Sprint("Menu ", i), Upload: strings.NewReader(fmt.Sprint("Fish ", i))})
	}
	if err := errors.Join(db.Create(&images).Error, db.Create(&documents).Error); err != nil {
		t.Fatal(err)
	}
	var sizes []media.StoredRendition
	for _, img := range images {
		for n := range 5 {
			sizes = append(sizes, media.StoredRendition{ImageID: img.ID, FilterSpec: fmt.Sprint("width-", n+1), Source: img.File, File: fmt.Sprintf("images/renditions/%d-%d.png", img.ID, n)})
		}
	}
	images[3].Upload, documents[3].Upload = bytes.NewReader(rampPNG(t, 9, 9)), strings.NewReader("Crab")
	if err := errors.Join(db.Create(&sizes).Error, db.Save(&images[3]).Error, db.Save(&documents[3]).Error, db.Delete(&images).Error, db.Delete(&documents).Error); err != nil {
		t.Fatal(err)
	}
	if former := formerRows(t, db); len(former) != 26 || len(filesIn(t, dir)) < 26 {
		t.Fatalf("there are %d former files, and %q", len(former), filesIn(t, dir))
	}
	heard := 0
	hooks.AfterDelete(func(context.Context, *media.Image) error { heard++; return nil })
	hooks.AfterDelete(func(context.Context, *media.Document) error { heard++; return nil })
	if n, err := emptyTrash(t.Context(), store, db); n != 24 || err != nil || heard != 0 {
		t.Errorf("%d are gone, %v, with %d signals", n, err, heard)
	}
	for _, model := range []any{&media.Image{}, &media.Document{}, &media.StoredRendition{}, &media.FormerFile{}, &trash.Entry{}} {
		var left int64
		if err := db.Unscoped().Model(model).Count(&left).Error; err != nil || left != 0 {
			t.Errorf("%d rows of a %T are left, %v", left, model, err)
		}
	}
	if files := filesIn(t, dir); len(files) != 0 {
		t.Errorf("there are %q", files)
	}
}

// Who empties the trash bin gets what is still in there, and what somebody else restores meanwhile stays, with its file.
func TestSomebodyRestoresFilesWhileOthersEmptyTheTrashBin(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx, other := t.Context(), store
	if db.Dialector.Name() == "postgres" { // two servers
		other = media.NewStore(db, store.Storage())
	}
	var documents []media.Document
	for i := range 120 {
		documents = append(documents, media.Document{Title: fmt.Sprint("Menu ", i), Upload: strings.NewReader(fmt.Sprint("Fish ", i))})
	}
	var entries []uint
	if err := errors.Join(db.Create(&documents).Error, db.Delete(&documents).Error, db.Model(&trash.Entry{}).Order("id").Pluck("id", &entries).Error); err != nil {
		t.Fatal(err)
	}
	var restored, deleted atomic.Int64
	var people sync.WaitGroup
	for i, by := range []*media.Store{store, other, store} {
		people.Go(func() {
			n, err := emptyTrash(ctx, by, db)
			if deleted.Add(n); err != nil {
				t.Errorf("emptying: %v", err)
			}
		})
		people.Go(func() {
			for at := len(entries) - 1 - i; at >= 0; at -= 3 {
				if err := by.Restore(ctx, entries[at]); err == nil {
					restored.Add(1)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) && err.Error() != "This cannot be restored: its file is gone." {
					t.Errorf("restoring: %v", err)
				}
			}
		})
	}
	people.Wait()
	var left []media.Document
	if err := errors.Join(store.Settle(ctx), db.Unscoped().Find(&left).Error); err != nil {
		t.Fatal(err)
	}
	for _, doc := range left {
		if got := readStored(t, store.Storage(), doc.File); doc.DeletedAt.Valid || got != strings.Replace(doc.Title, "Menu", "Fish", 1) {
			t.Errorf("%s was restored as %+v, and its file has %q", doc.Title, doc, got)
		}
	}
	if n := int(restored.Load()); n+int(deleted.Load()) != 120 || len(left) != n || len(filesIn(t, dir)) != n || len(formerRows(t, db))+len(binOf(t, db)) != 0 {
		t.Errorf("%d are restored and %d gone. There are %d documents and %d files, and %d things in the trash bin", n, deleted.Load(), len(left), len(filesIn(t, dir)), len(binOf(t, db)))
	}
}

// strictStorage does not let some files go, such as those that came from a backup and belong to somebody else.
type strictStorage struct{ media.StorageBackend }

func (s strictStorage) Delete(ctx context.Context, path string) error {
	if file, err := s.Get(ctx, path); err == nil {
		content, err := io.ReadAll(file)
		if err := errors.Join(err, file.Close()); err != nil || string(content) == "strict" && media.InTrash(path) {
			return errors.Join(err, errors.New("access denied"))
		}
	}
	return s.StorageBackend.Delete(ctx, path)
}

func TestFilesThatCannotBeDeletedKeepNoOtherThere(t *testing.T) {
	logs.UseDefault(slog.New(slog.DiscardHandler))
	defer logs.UseDefault(nil)
	_, db, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return strictStorage{b} })
	var documents []media.Document
	for i := range 60 {
		content := "Fish"
		if i%4 == 0 {
			content = "strict"
		}
		documents = append(documents, media.Document{Title: fmt.Sprint("Menu ", i), Upload: strings.NewReader(content)})
	}
	if err := errors.Join(db.Create(&documents).Error, db.Delete(&documents).Error); err != nil {
		t.Fatal(err)
	}
	if err := db.Unscoped().Delete(&documents).Error; err != nil || len(filesIn(t, dir)) != 15 {
		t.Errorf("%d files are left, want the 15 that cannot go, %v", len(filesIn(t, dir)), err)
	}
}

func TestAFileStaysInTheTrashWhenItsRowCannotComeBack(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := context.Background()
	if err := db.Exec("CREATE UNIQUE INDEX one_title ON gotail_documents (title) WHERE deleted_at IS NULL").Error; err != nil {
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
	if files := filesIn(t, dir); !slices.Equal(files, []string{"documents/new.txt", "trash/*"}) || lastTrashed(t, db).ID != e.ID {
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
	isMoved(keptFile(t, db, trash.Document, doc.ID))
	if err := store.Restore(ctx, lastTrashed(t, db).ID); err != nil {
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
