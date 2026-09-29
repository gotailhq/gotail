package media_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/internal/testutil"
)

func TestStoreDocumentUpload(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Document{}, &media.Image{})
	storage := media.NewLocalBackend(t.TempDir())
	s := media.NewStore(db, storage)
	ctx := context.Background()

	// A PDF with a known extension gets its MIME from the name.
	pdf := []byte("%PDF-1.4 fake document bytes")
	doc, err := s.UploadDocument(ctx, "Annual Report", "annual-report.pdf", bytes.NewReader(pdf), 1)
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
	bin, err := s.UploadDocument(ctx, "Archive", "archive.bin", bytes.NewReader([]byte("PK\x03\x04zip-ish")), 1)
	if err != nil {
		t.Fatal(err)
	}
	if bin.MimeType != "application/octet-stream" {
		t.Errorf("unknown ext mime = %q", bin.MimeType)
	}

	// Image bytes are rejected even with a non-image extension.
	img, err := s.UploadDocument(ctx, "Sneaky", "sneaky.pdf", bytes.NewReader(makeJPEG(t, 10, 10)), 1)
	if err == nil {
		t.Fatalf("image upload should be rejected, got %+v", img)
	}
	if !strings.Contains(err.Error(), "Images library") {
		t.Errorf("rejection = %q", err)
	}

	// Title update.
	if err := s.UpdateDocument(ctx, doc.ID, "Annual Report 2025"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetDocument(ctx, doc.ID)
	if got.Title != "Annual Report 2025" {
		t.Errorf("title = %q", got.Title)
	}

	// TitleForFile finds documents and images by storage path.
	if title := s.TitleForFile(ctx, doc.File); title != "Annual Report 2025" {
		t.Errorf("TitleForFile(document) = %q", title)
	}
	imgRec, err := s.Upload(ctx, "Pic", bytes.NewReader(makeJPEG(t, 10, 10)), 1)
	if err != nil {
		t.Fatal(err)
	}
	if title := s.TitleForFile(ctx, imgRec.File); title != "Pic" {
		t.Errorf("TitleForFile(image) = %q", title)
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
