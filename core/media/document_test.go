package media_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"errors"
	"gotail.org/core/media"
	"gotail.org/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
)

func TestStoreDocumentUpload(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Document{}, &media.FormerFile{}, &media.Image{})
	storage := media.NewLocalBackend(t.TempDir())
	s := media.NewStore(db, storage)
	ctx := context.Background()

	// A PDF with a known extension gets its MIME from the name.
	pdf := []byte("%PDF-1.4 fake document bytes")
	doc, err := s.UploadDocument(ctx, media.Document{Title: "Annual Report", DownloadFilename: "annual-report.pdf", UploadedBy: 1}, bytes.NewReader(pdf))
	if err != nil {
		t.Fatal(err)
	}
	if doc.MimeType != "application/pdf" || doc.FileSize != int64(len(pdf)) {
		t.Fatalf("upload = %+v", doc)
	}
	if !strings.HasSuffix(doc.File, ".pdf") {
		t.Errorf("stored path = %q", doc.File)
	}

	got, err := s.GetDocument(ctx, doc.ID)
	if err != nil || got.Title != "Annual Report" {
		t.Fatalf("GetDocument = %+v, %v", got, err)
	}

	// Unknown extension but not image bytes: stored as octet-stream.
	bin, err := s.UploadDocument(ctx, media.Document{Title: "Archive", DownloadFilename: "archive.bin", UploadedBy: 1}, bytes.NewReader([]byte("PK\x03\x04zip-ish")))
	if err != nil {
		t.Fatal(err)
	}
	if bin.MimeType != "application/octet-stream" {
		t.Errorf("unknown ext mime = %q", bin.MimeType)
	}

	// Image bytes are rejected even with a non-image extension.
	img, err := s.UploadDocument(ctx, media.Document{Title: "Sneaky", DownloadFilename: "sneaky.pdf", UploadedBy: 1}, bytes.NewReader(makeJPEG(t, 10, 10)))
	if err == nil {
		t.Fatalf("image upload should be rejected, got %+v", img)
	}
	if !strings.Contains(err.Error(), "under Images") {
		t.Errorf("rejection = %q", err)
	}

	if err := db.Model(doc).Update("title", "Annual Report 2025").Error; err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetDocument(ctx, doc.ID)
	if got.Title != "Annual Report 2025" {
		t.Errorf("title = %q", got.Title)
	}

	imgRec, err := s.UploadImage(ctx, media.Image{Title: "Pic", UploadedBy: 1}, bytes.NewReader(makeJPEG(t, 10, 10)))
	if err != nil {
		t.Fatal(err)
	}
	if title := s.DownloadNameForFile(ctx, imgRec.File); title != "Pic" {
		t.Errorf("an image is downloaded as %q", title)
	}

	// Delete removes the record and the file.
	if err := s.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDocument(ctx, doc.ID); err == nil {
		t.Error("document still present after delete")
	}
	ok, _ := storage.Exists(ctx, doc.File)
	if ok {
		t.Error("document file still present after delete")
	}
}

// bucket is a storage of a project that sends every file with net/http.
type bucket struct {
	media.StorageBackend
	url string
}

func (b bucket) Save(ctx context.Context, path string, reader io.Reader) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPut, b.url+"/"+path, reader)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

// S3 answers "411 Length Required" to a file without one, and net/http knows only that of a few readers.
func TestAStorageThatSendsFilesKnowsTheirLength(t *testing.T) {
	var got []int64
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got = append(got, r.ContentLength); r.ContentLength < 0 {
			http.Error(w, "MissingContentLength", http.StatusLengthRequired)
		}
	}))
	defer s3.Close()
	store := media.NewStore(testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{}), bucket{media.NewLocalBackend(t.TempDir()), s3.URL})
	for _, size := range []int64{1000, 3 << 20} {
		path := filepath.Join(t.TempDir(), "menu.pdf")
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := store.UploadDocument(t.Context(), media.Document{Title: "Menu", DownloadFilename: "menu.pdf"}, file); err != nil || got[len(got)-1] != size {
			t.Errorf("a document of %d bytes is sent with a length of %d, %v", size, got, err)
		}
	}
}
