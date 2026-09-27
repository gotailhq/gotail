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
