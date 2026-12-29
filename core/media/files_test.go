package media_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/internal/logs"
	"gotail.org/internal/testutil"
)

// recordingStorage records the path of every write.
type recordingStorage struct {
	media.StorageBackend
	paths []string
}

func (s *recordingStorage) Save(ctx context.Context, path string, r io.Reader) error {
	s.paths = append(s.paths, path)
	return s.StorageBackend.Save(ctx, path, r)
}

func newProbeStore(t *testing.T) (*media.Store, *recordingStorage) {
	t.Helper()
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	rec := &recordingStorage{StorageBackend: media.NewLocalBackend(t.TempDir())}
	return media.NewStore(db, rec), rec
}

func TestStoredPathsCarryNoDate(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefix(img.File, "images/original/") {
		t.Errorf("original at %q, want it under images/original/", img.File)
	}

	doc, err := store.UploadDocument(ctx, media.Document{Title: "notes", DownloadFilename: "notes.txt"}, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefix(doc.File, "documents/") {
		t.Errorf("document at %q, want it under documents/", doc.File)
	}

	for _, p := range []string{img.File, doc.File} {
		for _, dated := range []string{"/20", "/19"} {
			if contains(p, dated) {
				t.Errorf("stored path %q looks like it carries a date", p)
			}
		}
	}
}

func TestRenditionsAreSeparateFromOriginals(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 40, 40)))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := store.MakeRendition(ctx, img.ID, "width-10")
	if err != nil {
		t.Fatal(err)
	}

	if !hasPrefix(rd.File, "images/renditions/") {
		t.Errorf("rendition at %q, want images/renditions/...", rd.File)
	}
	if img.File == rd.File {
		t.Error("an original and its rendition resolved to one path")
	}
}

func TestRenditionNameCarriesTheSpec(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "photo", OriginalFilename: "Team Photo (final).jpg"}, bytes.NewReader(makeJPEG(t, 800, 600)))
	if err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{
		"width-400":                           "images/renditions/photo.width-400.jpg",
		"fill-300x150|format-jpeg|quality-60": "images/renditions/photo.fill-300x150.format-jpeg.quality-60.jpg",
		"max-400x400|format-webp":             "images/renditions/photo.max-400x400.format-webp.webp",
		" width-300 | format-webp":            "images/renditions/photo.width-300.format-webp.webp",
	} {
		rd, err := store.MakeRendition(ctx, img.ID, spec)
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if rd.File != want {
			t.Errorf("%s stored at %q, want %q", spec, rd.File, want)
		}
	}

	plain, err := store.UploadImage(ctx, media.Image{Title: "no name"}, bytes.NewReader(makeJPEG(t, 100, 100)))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := store.MakeRendition(ctx, plain.ID, "width-50")
	if err != nil {
		t.Fatal(err)
	}
	if rd.File != "images/renditions/no-name.width-50.jpg" {
		t.Errorf("nameless image stored at %q", rd.File)
	}

	// Two images with the same filename but different bytes get a rendition file each.
	first, err := store.UploadImage(ctx, media.Image{OriginalFilename: "Roman_Popov.jpg"}, bytes.NewReader(makeJPEG(t, 400, 400)))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.UploadImage(ctx, media.Image{OriginalFilename: "Roman_Popov.jpg"}, bytes.NewReader(differentJPEG(t, 400, 400)))
	if err != nil {
		t.Fatal(err)
	}
	ra, err := store.MakeRendition(ctx, first.ID, "width-100")
	if err != nil {
		t.Fatal(err)
	}
	rb, err := store.MakeRendition(ctx, second.ID, "width-100")
	if err != nil {
		t.Fatal(err)
	}
	if ra.File == rb.File {
		t.Errorf("two images share one rendition file: %q", ra.File)
	}
	if ra.File != "images/renditions/roman-popov.width-100.jpg" {
		t.Errorf("first stored at %q", ra.File)
	}
	if !hasPrefix(rb.File, "images/renditions/roman-popov-") {
		t.Errorf("second stored at %q, want the name suffixed", rb.File)
	}
	if !strings.HasSuffix(rb.File, ".jpg") {
		t.Errorf("second stored at %q, want the extension kept", rb.File)
	}
	if exists, _ := store.Storage().Exists(ctx, rb.File); !exists {
		t.Errorf("the suffixed name does not name a stored file: %q", rb.File)
	}
}

func TestARenditionHasTheExtensionOfItsFormat(t *testing.T) {
	store, storage := newProbeStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{OriginalFilename: "photo.html"}, bytes.NewReader(makeJPEG(t, 80, 80)))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := store.MakeRendition(ctx, img.ID, "width-50")
	if err != nil {
		t.Fatal(err)
	}
	if rd.File != "images/renditions/photo.width-50.jpg" {
		t.Errorf("a JPEG named photo.html has the rendition %q", rd.File)
	}

	var buf bytes.Buffer
	if err := gif.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 80, 80)), nil); err != nil {
		t.Fatal(err)
	}
	if img, err = store.UploadImage(ctx, media.Image{OriginalFilename: "anim.gif"}, &buf); err != nil {
		t.Fatal(err)
	}
	if rd, err = store.MakeRendition(ctx, img.ID, "width-50"); err != nil {
		t.Fatal(err)
	}
	if rd.File != "images/renditions/anim.width-50.png" {
		t.Errorf("a GIF has the rendition %q", rd.File)
	}
	if _, err := png.Decode(strings.NewReader(readStored(t, storage, rd.File))); err != nil {
		t.Errorf("%s is not a PNG: %v", rd.File, err)
	}
}

func TestManyUploadsOfOneNameStayApart(t *testing.T) {
	store, storage := newProbeStore(t)
	ctx := context.Background()

	seen := map[string]bool{}
	for i := 0; i < 25; i++ {
		body := makeJPEG(t, 10+i, 10)
		img, err := store.UploadImage(ctx, media.Image{Title: "same", OriginalFilename: "photo.jpg"}, bytes.NewReader(body))
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
		if seen[img.File] {
			t.Fatalf("upload %d reused %q", i, img.File)
		}
		seen[img.File] = true
		if exists, _ := storage.Exists(ctx, img.File); !exists {
			t.Errorf("upload %d: %q is not stored", i, img.File)
		}
	}
	if len(seen) != 25 {
		t.Errorf("%d distinct paths for 25 uploads", len(seen))
	}
	if !seen["images/original/same.jpg"] {
		t.Error("the first upload did not get the plain name")
	}
}

func readStored(t *testing.T, storage media.StorageBackend, path string) string {
	t.Helper()
	rc, err := storage.Get(context.Background(), path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

func TestDeletingOneOfTwoIdenticalImagesKeepsTheOther(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	body := makeJPEG(t, 200, 200)
	first, err := store.UploadImage(ctx, media.Image{Title: "Photo", OriginalFilename: "photo.jpg"}, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.UploadImage(ctx, media.Image{Title: "Photo", OriginalFilename: "photo.jpg"}, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if first.File == second.File {
		t.Errorf("two records share the file %q", first.File)
	}
	gone, err := store.Thumbnail(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	thumb, err := store.Thumbnail(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{second.File, thumb.File} {
		if ok, _ := storage.Exists(ctx, path); !ok {
			t.Errorf("deleting one image removed %s, which the other one uses", path)
		}
	}
	for _, path := range []string{first.File, gone.File} {
		if ok, _ := storage.Exists(ctx, path); ok {
			t.Errorf("%s outlived its image", path)
		}
	}
}

func TestDeletingOneOfTwoIdenticalDocumentsKeepsTheOther(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	first, err := store.UploadDocument(ctx, media.Document{Title: "a", DownloadFilename: "report.txt"}, strings.NewReader("same"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.UploadDocument(ctx, media.Document{Title: "b", DownloadFilename: "report.txt"}, strings.NewReader("same"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if got := readStored(t, storage, second.File); got != "same" {
		t.Errorf("the other document holds %q", got)
	}
	if doc, err := store.GetDocument(ctx, second.ID); err != nil || doc.Title != "b" {
		t.Errorf("the other document is %+v, %v", doc, err)
	}
	if ok, _ := storage.Exists(ctx, first.File); ok {
		t.Errorf("%s outlived its document", first.File)
	}
}

// A project may point two records at one file itself.
func TestDeletingARecordKeepsAFileAnotherRecordNames(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	first, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	copied := *first
	copied.ID = 0
	if err := store.SaveImage(ctx, &copied); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, copied.File); !ok {
		t.Error("the file was removed while a record still names it")
	}
	if err := store.Delete(ctx, copied.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, copied.File); ok {
		t.Error("the file outlived its last record")
	}
}

func TestDeletingAMissingRecordIsAnError(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	if err := store.Delete(ctx, 99); err == nil {
		t.Error("deleting an image that does not exist succeeded")
	}
	if err := store.DeleteDocument(ctx, 99); err == nil {
		t.Error("deleting a document that does not exist succeeded")
	}
}

func TestSavingWhatSomebodyHasDeletedDoesNotBringItBack(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := t.Context()
	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := store.UploadDocument(ctx, media.Document{Title: "two", DownloadFilename: "two.txt"}, strings.NewReader("two"))
	if err := errors.Join(err, store.Delete(ctx, img.ID), store.DeleteDocument(ctx, doc.ID)); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{"image": store.SaveImage(ctx, img), "document": store.SaveDocument(ctx, doc)} {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("saving the %s: %v", what, err)
		}
	}
	_, images, _ := store.ImagesPage(ctx, media.LibraryFilter{})
	_, docs, _ := store.DocumentsPage(ctx, media.LibraryFilter{})
	if images+docs != 0 {
		t.Errorf("there are %d images and %d documents again", images, docs)
	}
}

func TestAFailedUploadLeavesNoFileAndHurtsNoOther(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	storage := &recordingStorage{StorageBackend: media.NewLocalBackend(t.TempDir())}
	store := media.NewStore(db, storage)
	ctx := context.Background()

	body := makeJPEG(t, 8, 8)
	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := store.UploadDocument(ctx, media.Document{Title: "one", DownloadFilename: "one.txt"}, strings.NewReader("doc"))
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused")
	if err := db.Callback().Create().Before("gorm:create").Register("test:refuse", func(tx *gorm.DB) { _ = tx.AddError(refused) }); err != nil {
		t.Fatal(err)
	}
	before := len(storage.paths)
	if _, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(body)); err == nil {
		t.Fatal("the refused image was accepted")
	}
	if _, err := store.UploadDocument(ctx, media.Document{Title: "one", DownloadFilename: "one.txt"}, strings.NewReader("doc")); err == nil {
		t.Fatal("the refused document was accepted")
	}
	for _, path := range []string{img.File, doc.File} {
		if ok, _ := storage.Exists(ctx, path); !ok {
			t.Errorf("a failed upload removed %s of another record", path)
		}
	}
	for _, path := range storage.paths[before:] {
		if ok, _ := storage.Exists(ctx, path); ok {
			t.Errorf("a failed upload left %s behind", path)
		}
	}
}

func TestAnUploadNeverTakesTheNameOfAFileAlreadyStored(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	if err := storage.Save(ctx, "documents/notes.txt", strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	doc, err := store.UploadDocument(ctx, media.Document{Title: "notes", DownloadFilename: "notes.txt"}, strings.NewReader("new"))
	if err != nil {
		t.Fatal(err)
	}
	if got := readStored(t, storage, doc.File); got != "new" {
		t.Errorf("the new document holds %q", got)
	}
	if got := readStored(t, storage, "documents/notes.txt"); got != "old" {
		t.Errorf("the file already there now holds %q", got)
	}
}

// slowStorage lets something happen right after it has said whether there is a file.
type slowStorage struct {
	media.StorageBackend
	meanwhile func()
}

func (s *slowStorage) Exists(ctx context.Context, path string) (bool, error) {
	there, err := s.StorageBackend.Exists(ctx, path)
	if do := s.meanwhile; do != nil {
		s.meanwhile = nil
		do()
	}
	return there, err
}

func TestTwoProgramsNeverWriteOverAFileOfEachOther(t *testing.T) {
	db, storage := testutil.NewTestDB(t, &media.Image{}, &media.Document{}), media.NewLocalBackend(t.TempDir())
	slow := &slowStorage{StorageBackend: storage}
	mine, theirs := media.NewStore(db, slow), media.NewStore(db, storage)
	upload := func(store *media.Store, text string) *media.Document {
		t.Helper()
		doc, err := store.UploadDocument(t.Context(), media.Document{Title: text, DownloadFilename: "report.pdf"}, strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	var second *media.Document
	slow.meanwhile = func() { second = upload(theirs, "Theirs") }
	for _, doc := range []*media.Document{upload(mine, "Mine"), second} {
		if got := readStored(t, storage, doc.File); got != doc.Title {
			t.Errorf("%s has %q, want %q", doc.File, got, doc.Title)
		}
	}
}

// takenStorage has a file at every path.
type takenStorage struct {
	media.StorageBackend
	knows bool // before Save
	saves int
}

func (s *takenStorage) Exists(context.Context, string) (bool, error) { return s.knows, nil }
func (s *takenStorage) Save(context.Context, string, io.Reader) error {
	s.saves++
	return fmt.Errorf("saving: %w", fs.ErrExist)
}

func TestAnUploadGivesUpWhenThereIsNoPlaceForIt(t *testing.T) {
	disk := t.TempDir()
	taken := &takenStorage{StorageBackend: media.NewLocalBackend(disk)}
	storages := map[string]media.StorageBackend{
		"every name is taken":           &takenStorage{StorageBackend: media.NewLocalBackend(disk), knows: true},
		"somebody else is always there": taken,
	}
	if err := os.Symlink(filepath.Join(disk, "not mounted"), filepath.Join(disk, "media")); err == nil { // Windows may refuse it
		storages["the folder is a link to a disk that is gone"] = media.NewLocalBackend(filepath.Join(disk, "media"))
	}
	for name, storage := range storages {
		store := media.NewStore(testutil.NewTestDB(t, &media.Image{}, &media.Document{}), storage)
		if _, err := store.UploadDocument(t.Context(), media.Document{Title: "Menu", DownloadFilename: "menu.pdf"}, strings.NewReader("Fish")); err == nil {
			t.Errorf("%s, and there is no error", name)
		}
	}
	if taken.saves != 10 {
		t.Errorf("it was tried %d times", taken.saves)
	}
}

func TestConcurrentUploadsOfOneNameKeepTheirOwnBytes(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	docs := make([]*media.Document, 8)
	var wg sync.WaitGroup
	for i := range docs {
		wg.Go(func() {
			doc, err := store.UploadDocument(ctx, media.Document{Title: "notes", DownloadFilename: "notes.txt"}, strings.NewReader(fmt.Sprint("body ", i)))
			if err != nil {
				t.Errorf("upload %d: %v", i, err)
				return
			}
			docs[i] = doc
		})
	}
	wg.Wait()
	for i, doc := range docs {
		if doc == nil {
			continue
		}
		if got, want := readStored(t, storage, doc.File), fmt.Sprint("body ", i); got != want {
			t.Errorf("%s holds %q, want %q", doc.File, got, want)
		}
	}
}

// Two stores over one database stand for two processes.
func TestConcurrentFirstRequestsForARenditionAgree(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	storage := media.NewLocalBackend(t.TempDir())
	stores := []*media.Store{media.NewStore(db, storage), media.NewStore(db, storage)}
	ctx := context.Background()

	img, err := stores[0].UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 300, 300)))
	if err != nil {
		t.Fatal(err)
	}
	files := make([]string, 12)
	var wg sync.WaitGroup
	for i := range files {
		wg.Go(func() {
			rd, err := stores[i%2].MakeRendition(ctx, img.ID, "width-120")
			if err != nil {
				t.Errorf("request %d: %v", i, err)
				return
			}
			files[i] = rd.File
		})
	}
	wg.Wait()
	for i, f := range files {
		if f != files[0] {
			t.Errorf("request %d got %q, request 0 got %q", i, f, files[0])
		}
	}
	if ok, _ := storage.Exists(ctx, files[0]); !ok {
		t.Errorf("the rendition's file %q is not stored", files[0])
	}
}

// waitingStorage lets nobody read before open is closed.
type waitingStorage struct {
	media.StorageBackend
	readers atomic.Int32
	open    chan struct{}
}

func (s *waitingStorage) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	s.readers.Add(1)
	<-s.open
	return s.StorageBackend.Get(ctx, path)
}

// A storage can be a disk in the network that is gone, and does not come back for hours.
func TestAPictureDoesNotWaitForTheFileOfAnotherOne(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1)) // so that one picture takes all the room
	synctest.Test(t, func(t *testing.T) {
		db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
		storage := &waitingStorage{StorageBackend: media.NewLocalBackend(t.TempDir()), open: make(chan struct{})}
		stuck, store := media.NewStore(db, storage), media.NewStore(db, storage.StorageBackend)
		upload := func(store *media.Store) uint {
			t.Helper()
			img, err := store.UploadImage(t.Context(), media.Image{Title: "Quay"}, bytes.NewReader(makeJPEG(t, 60, 60)))
			if err != nil {
				t.Fatal(err)
			}
			return img.ID
		}
		var wg sync.WaitGroup
		first, begun := upload(store), time.Now()
		for i := range 9 {
			id := first // several visitors of one page
			if i > 2 {
				id = upload(store)
			}
			wg.Go(func() {
				_, err := stuck.MakeRendition(t.Context(), id, "width-20")
				if waited := time.Since(begun); err == nil || !strings.Contains(err.Error(), "the storage has not answered") || waited > 2*time.Minute+time.Second {
					t.Errorf("after %v the error is %v", waited, err)
				}
			})
		}
		time.Sleep(10 * time.Second)
		if n := storage.readers.Load(); n != 2 { // on a small server they need the most
			t.Errorf("%d originals are in memory at once, want 2", n)
		}
		upload(stuck) // a new one is in memory already
		wg.Wait()
		close(storage.open)
		if _, err := stuck.MakeRendition(t.Context(), first, "width-20"); err != nil {
			t.Errorf("the storage is back, and the error is %v", err)
		}
	})
}

func TestAPhotoIsReadOnceForSeveralSizes(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	storage := &waitingStorage{StorageBackend: media.NewLocalBackend(t.TempDir()), open: make(chan struct{})}
	close(storage.open)
	store := media.NewStore(db, storage)
	media.UseDefaultStore(store)
	defer media.UseDefaultStore(nil)

	img, err := store.UploadImage(t.Context(), media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 60, 40)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Thumbnail(t.Context(), img.ID); err != nil {
		t.Fatal(err)
	}
	if n := storage.readers.Swap(0); n != 0 {
		t.Errorf("the file of a new image is read %d times, although it has just been in memory", n)
	}
	sizes, err := img.Renditions(t.Context(), "width-10", "width-20", "fill-30x30", "width-20")
	if err != nil {
		t.Fatal(err)
	}
	if n := storage.readers.Swap(0); n != 1 {
		t.Errorf("the file is read %d times for three sizes, want once", n)
	}
	for i, width := range []int{10, 20, 30, 20} {
		if sizes[i].Width != width {
			t.Errorf("size %d is %d wide, want %d", i, sizes[i].Width, width)
		}
	}
	if _, err := img.Renditions(t.Context(), "width-20", "width-11", "width-oops"); err == nil || !strings.HasPrefix(err.Error(), "width-11, width-oops: ") {
		t.Errorf("error = %v, want one that names the sizes", err)
	}
}

func TestImagesDeletedAtTheSameMoment(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	storage := media.NewLocalBackend(t.TempDir())
	store := media.NewStore(db, storage)
	ctx := context.Background()

	var images []uint
	var files []string
	for i := range 8 {
		img, err := store.UploadImage(ctx, media.Image{Title: fmt.Sprint("image ", i)}, bytes.NewReader(makeJPEG(t, 60, 60)))
		if err != nil {
			t.Fatal(err)
		}
		rd, err := store.MakeRendition(ctx, img.ID, "width-20")
		if err != nil {
			t.Fatal(err)
		}
		images, files = append(images, img.ID), append(files, rd.File)
	}
	var wg sync.WaitGroup
	for _, id := range images {
		wg.Go(func() {
			if err := store.Delete(ctx, id); err != nil {
				t.Errorf("image %d: %v", id, err)
			}
		})
	}
	wg.Wait()
	var left int64
	db.Model(&media.StoredRendition{}).Count(&left)
	if left != 0 {
		t.Errorf("%d renditions of deleted images are left", left)
	}
	for _, file := range files {
		if ok, _ := storage.Exists(ctx, file); ok {
			t.Errorf("the file %q is still stored", file)
		}
	}
}

type stuckStorage struct{ media.StorageBackend }

func (stuckStorage) Delete(context.Context, string) error { return errors.New("disk is stuck") }

func TestAFileThatCannotBeRemovedIsLogged(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Document{})
	store := media.NewStore(db, stuckStorage{media.NewLocalBackend(t.TempDir())})
	var log bytes.Buffer
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer logs.UseDefault(nil)
	doc, err := store.UploadDocument(context.Background(), media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(context.Background(), doc.ID); err != nil {
		t.Fatal(err)
	}
	if want := "gotail media: removing documents/a.txt: disk is stuck"; !strings.Contains(log.String(), want) {
		t.Errorf("log = %q, want %q in it", log.String(), want)
	}
}

func contains(haystack, needle string) bool { return strings.Contains(haystack, needle) }

func hasPrefix(s, prefix string) bool { return strings.HasPrefix(s, prefix) }

// onlySizes takes files and reads them, as a storage somewhere else does.
type onlySizes struct {
	media.StorageBackend
	saved int64
}

func (s *onlySizes) Save(_ context.Context, _ string, r io.Reader) (err error) {
	s.saved, err = io.Copy(io.Discard, r)
	return err
}

// On a small server a few documents at the same moment would take all of its memory.
func TestADocumentOnTheDiskOfTheServerIsNeverInMemory(t *testing.T) {
	const size = 40 << 20
	folder := t.TempDir()
	store := media.NewStore(testutil.NewTestDB(t, &media.Image{}, &media.Document{}), media.NewLocalBackend(folder))
	store.SetMaxUploadSize(size)
	file, err := os.Create(filepath.Join(t.TempDir(), "plan.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	doc, err := store.UploadDocument(t.Context(), media.Document{Title: "Plan", DownloadFilename: "plan.pdf"}, file)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	stored, err := os.Stat(filepath.Join(folder, doc.File))
	if used := after.TotalAlloc - before.TotalAlloc; err != nil || used > 8<<20 || stored.Size() != size {
		t.Errorf("%d MB of memory for a file with %d bytes, %v", used>>20, size, err)
	}
}

// A storage of the project gets it in memory, see inMemory, but only once.
func TestADocumentIsInMemoryOnceForAStorageElsewhere(t *testing.T) {
	const size = 40 << 20
	storage := &onlySizes{StorageBackend: media.NewLocalBackend(t.TempDir())}
	store := media.NewStore(testutil.NewTestDB(t, &media.Image{}, &media.Document{}), storage)
	store.SetMaxUploadSize(size)
	file, err := os.Create(filepath.Join(t.TempDir(), "plan.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	doc, err := store.UploadDocument(t.Context(), media.Document{Title: "Plan", DownloadFilename: "plan.pdf"}, file)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > size+8<<20 || doc.FileSize != size || storage.saved != size {
		t.Errorf("%d MB of memory for a file with %d bytes, of which %d were stored", used>>20, doc.FileSize, storage.saved)
	}
	var tooLarge *media.TooLargeError
	if err := file.Truncate(size + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UploadDocument(t.Context(), media.Document{DownloadFilename: "plan.pdf"}, file); !errors.As(err, &tooLarge) || tooLarge.Limit != size {
		t.Errorf("one byte more: %v", err)
	}
	// What can only be read once, or has been read in part, is stored as well.
	if _, err := file.Seek(size-5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]io.Reader{"a stream": io.LimitReader(file, 3), "a text": strings.NewReader("abc")} {
		if doc, err := store.UploadDocument(t.Context(), media.Document{DownloadFilename: "a.txt"}, r); err != nil || doc.FileSize != 3 || storage.saved != 3 {
			t.Errorf("%s: %+v, %v, and %d bytes were stored", name, doc, err, storage.saved)
		}
	}
}
