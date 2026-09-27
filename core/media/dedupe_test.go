package media_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/internal/testutil"
)

// recordingStorage counts every write, so a test can see how many times bytes
// reach storage rather than only what the rows claim.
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
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{}, &media.Document{})
	rec := &recordingStorage{StorageBackend: media.NewLocalStorage(t.TempDir())}
	return media.NewStore(db, rec), rec
}

// TestStoredPathsAreTheContentHashWithNoDate: the name is the hash of the
// contents in all three trees, with no date anywhere. A date would make the same
// bytes land at a different path next month, so the file would be stored twice
// and its URL would change.
func TestStoredPathsAreTheContentHashWithNoDate(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.Upload(ctx, "one", bytes.NewReader(makeJPEG(t, 8, 8)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefix(img.File, "images/original/") {
		t.Errorf("original at %q, want it under images/original/", img.File)
	}

	doc, err := store.UploadDocument(ctx, "notes", "notes.txt", strings.NewReader("hello"), 0)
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

// TestIdenticalUploadsShareOneFile covers both libraries: identical bytes resolve
// to one path whenever they arrive, so the file is stored once. The records stay
// separate, because a title belongs to the record and not to the bytes.
func TestIdenticalUploadsShareOneFile(t *testing.T) {
	store, rec := newProbeStore(t)
	ctx := context.Background()

	body := makeJPEG(t, 8, 8)
	first, err := store.Upload(ctx, "one", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Upload(ctx, "two", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.File != second.File {
		t.Fatalf("identical image bytes stored at two paths: %q and %q", first.File, second.File)
	}
	if first.ID == second.ID {
		t.Error("the two uploads should still be two records")
	}
	// The originals are what dedup is about: the thumbnail is made per record,
	// so it is not part of this count.
	var originals int
	for _, p := range rec.paths {
		if strings.HasPrefix(p, "images/original/") {
			originals++
		}
	}
	if originals != 1 {
		t.Errorf("wrote %d originals for two identical image uploads, want 1: %v", originals, rec.paths)
	}

	// The same for the document library. The name is part of the stored path now,
	// so it is the same name over the same bytes that shares a file.
	d1, err := store.UploadDocument(ctx, "a", "report.txt", strings.NewReader("same"), 0)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := store.UploadDocument(ctx, "b", "report.txt", strings.NewReader("same"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if d1.File != d2.File {
		t.Fatalf("identical document bytes under one name stored at two paths: %q and %q", d1.File, d2.File)
	}
}

// TestRenditionsAreSeparateFromOriginals: the two are different things with
// different lifetimes and must not be mixed in one directory.
func TestRenditionsAreSeparateFromOriginals(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.Upload(ctx, "one", bytes.NewReader(makeJPEG(t, 40, 40)), 0)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := store.Rendition(ctx, img.ID, "width-10")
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

// TestRenditionNameCarriesTheSpec: a rendition is named after the image it came
// from and the spec it was made for, in the shape Wagtail uses. Nothing resolves
// a rendition by its name — the row holds the path — so the name is there to be
// read.
func TestRenditionNameCarriesTheSpec(t *testing.T) {
	store, _ := newProbeStore(t)
	ctx := context.Background()

	img, err := store.UploadNamed(ctx, "photo", "Team Photo (final).jpg", bytes.NewReader(makeJPEG(t, 800, 600)), 0)
	if err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{
		"width-400":                           "images/renditions/team-photo-final.width-400.jpg",
		"fill-300x150|format-jpeg|quality-60": "images/renditions/team-photo-final.fill-300x150.format-jpeg.quality-60.jpg",
		"max-128x128|format-webp":             "images/renditions/team-photo-final.max-128x128.format-webp.webp",
	} {
		rd, err := store.Rendition(ctx, img.ID, spec)
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if rd.File != want {
			t.Errorf("%s stored at %q, want %q", spec, rd.File, want)
		}
	}

	// An image uploaded without a filename still gets a Name.
	plain, err := store.Upload(ctx, "no name", bytes.NewReader(makeJPEG(t, 100, 100)), 0)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := store.Rendition(ctx, plain.ID, "width-50")
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefix(rd.File, "images/renditions/file.width-50.") {
		t.Errorf("nameless image stored at %q", rd.File)
	}

	// Two images whose names and specs match get one file each, numbered rather
	// than one replacing the other: a rendition belongs to its image. Different
	// bytes, or the two would legitimately share a file.
	first, err := store.UploadNamed(ctx, "a", "Roman_Popov.jpg", bytes.NewReader(makeJPEG(t, 400, 400)), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.UploadNamed(ctx, "b", "Roman_Popov.jpg", bytes.NewReader(differentJPEG(t, 400, 400)), 0)
	if err != nil {
		t.Fatal(err)
	}
	ra, err := store.Rendition(ctx, first.ID, "width-100")
	if err != nil {
		t.Fatal(err)
	}
	rb, err := store.Rendition(ctx, second.ID, "width-100")
	if err != nil {
		t.Fatal(err)
	}
	if ra.File == rb.File {
		t.Errorf("two images share one rendition file: %q", ra.File)
	}
	if ra.File != "images/renditions/roman-popov.width-100.jpg" {
		t.Errorf("first stored at %q", ra.File)
	}
	// The second gets a random suffix, not a count: one lookup, and no name it
	// could reuse if another is deleted.
	if !hasPrefix(rb.File, "images/renditions/roman-popov.width-100_") {
		t.Errorf("second stored at %q, want the name suffixed", rb.File)
	}
	if !strings.HasSuffix(rb.File, ".jpg") {
		t.Errorf("second stored at %q, want the extension kept", rb.File)
	}
	if exists, _ := store.Storage().Exists(ctx, rb.File); !exists {
		t.Errorf("the suffixed name does not name a stored file: %q", rb.File)
	}
}

// TestManyUploadsOfOneNameStayApart: the suffix is random rather than counted,
// so each upload of the same filename is one lookup and every file is its own.
func TestManyUploadsOfOneNameStayApart(t *testing.T) {
	store, storage := newProbeStore(t)
	ctx := context.Background()

	seen := map[string]bool{}
	for i := 0; i < 25; i++ {
		body := makeJPEG(t, 10+i, 10)
		img, err := store.UploadNamed(ctx, "same", "photo.jpg", bytes.NewReader(body), 0)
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
	if !seen["images/original/photo.jpg"] {
		t.Error("the first upload did not get the plain name")
	}
}

// TestDeletingOneOfTwoRowsSharingAFileKeepsTheFile: two records can share one
// stored file, so deleting one must not remove the file the other still points
// at — and the last reference must still clean it up. Both libraries.
func TestDeletingOneOfTwoRowsSharingAFileKeepsTheFile(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{}, &media.Document{})
	storage := media.NewLocalStorage(t.TempDir())
	store := media.NewStore(db, storage)
	ctx := context.Background()

	body := makeJPEG(t, 8, 8)
	first, err := store.Upload(ctx, "first", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Upload(ctx, "second", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, second.File); !ok {
		t.Errorf("deleting image %d removed the file image %d still points at", first.ID, second.ID)
	}
	if err := store.Delete(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, second.File); ok {
		t.Errorf("the image file outlived its last reference: %s", second.File)
	}

	d1, err := store.UploadDocument(ctx, "one", "one.txt", strings.NewReader("doc"), 0)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := store.UploadDocument(ctx, "two", "two.txt", strings.NewReader("doc"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDocument(ctx, d1.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, d2.File); !ok {
		t.Errorf("deleting document %d removed the file document %d still points at", d1.ID, d2.ID)
	}
	if err := store.DeleteDocument(ctx, d2.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := storage.Exists(ctx, d2.File); ok {
		t.Errorf("the document file outlived its last reference: %s", d2.File)
	}
}

func contains(haystack, needle string) bool { return strings.Contains(haystack, needle) }

func hasPrefix(s, prefix string) bool { return strings.HasPrefix(s, prefix) }
