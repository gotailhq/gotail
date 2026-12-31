package media_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/internal/testutil"
)

func newURLStore(t *testing.T) (*media.Store, media.StorageBackend) {
	t.Helper()
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{})
	storage := media.NewLocalBackend(t.TempDir())
	return media.NewStore(db, storage), storage
}

// TestURLCarriesTheFilename: an image is named after its title, or after its filename
// when it has none.
func TestURLCarriesTheFilename(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "Team photo", OriginalFilename: "Team Photo (final).JPG"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if img.File != "images/original/team-photo.jpg" {
		t.Errorf("stored path = %q, want the slug of the title and the sniffed type", img.File)
	}

	untitled, err := store.UploadImage(ctx, media.Image{OriginalFilename: "Team Photo (final).JPG"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if untitled.File != "images/original/team-photo-final.jpg" {
		t.Errorf("stored path = %q, want the slug of the filename", untitled.File)
	}
	if want := "/media/" + img.File; img.URL() != want {
		t.Errorf("URL = %q, want %q", img.URL(), want)
	}
	if exists, _ := storage.Exists(ctx, strings.TrimPrefix(img.URL(), "/media/")); !exists {
		t.Errorf("the URL names a file that is not stored: %q", img.URL())
	}

	doc, err := store.UploadDocument(ctx, media.Document{Title: "Report", DownloadFilename: "Annual Report 2025.pdf"}, strings.NewReader("pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if doc.File != "documents/annual-report-2025.pdf" {
		t.Errorf("document path = %q", doc.File)
	}
	if want := "/media/" + doc.File; doc.URL() != want {
		t.Errorf("document URL = %q, want %q", doc.URL(), want)
	}
}

func TestUploadWithoutAFilenameGetsAGenericName(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if img.File != "images/original/file.jpg" {
		t.Errorf("stored path = %q, want a generic name", img.File)
	}
}

func TestStoredNames(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	for _, tc := range []struct{ title, filename, want string }{
		{"Dr. Smith portrait", "IMG_1.jpg", "dr-smith-portrait.jpg"},
		{"Before/After", "IMG_2.jpg", "before-after.jpg"},
		{"holiday.JPG", "holiday.JPG", "holiday.jpg"},
		{"東京", "tokyo-at-night.jpg", "tokyo-at-night.jpg"},
		{"東京", "東京.jpg", "file.jpg"},
		{"Гавань у Києві", "IMG_3.jpg", "havan-u-kyyevi.jpg"},
		{"Гавань и маяк", "IMG_4.jpg", "gavan-i-mayak.jpg"},
		{"Crème brûlée", "IMG_5.jpg", "creme-brulee.jpg"},
		{"Cre\u0301me", "IMG_6.jpg", "creme.jpg"},
	} {
		img, err := store.UploadImage(ctx, media.Image{Title: tc.title, OriginalFilename: tc.filename}, bytes.NewReader(makeJPEG(t, 8, 8)))
		if err != nil {
			t.Fatal(err)
		}
		if want := "images/original/" + tc.want; img.File != want {
			t.Errorf("%q (%s) is stored as %q, want %q", tc.title, tc.filename, img.File, want)
		}
	}

	doc, err := store.UploadDocument(ctx, media.Document{Title: "odd", DownloadFilename: "data.x y;z"}, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	if doc.File != "documents/data.bin" {
		t.Errorf("a document with an unusable extension is stored as %q", doc.File)
	}
}

func TestARecordWithoutAFilenameHasNone(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := store.UploadDocument(ctx, media.Document{Title: "one"}, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	if img.OriginalFilename != "" || doc.DownloadFilename != "" {
		t.Errorf("filenames = %q and %q, want none", img.OriginalFilename, doc.DownloadFilename)
	}
}

func TestPathUnsafeFilenamesAreReducedToASlug(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	for _, name := range []string{
		"../../etc/passwd",
		`..\..\windows\system32\evil`,
		"a/b/c",
		"...",
		"   ",
		"name with \x00 a nul",
		"UPPER Case Spaces!.JPG",
	} {
		img, err := store.UploadImage(ctx, media.Image{OriginalFilename: name}, bytes.NewReader(makeJPEG(t, 8, 8)))
		if err != nil {
			t.Fatalf("upload %q: %v", name, err)
		}
		if strings.Contains(img.File, "..") {
			t.Errorf("filename %q produced path %q, which contains a parent reference", name, img.File)
		}
		if strings.ContainsAny(img.File, `\`) {
			t.Errorf("filename %q produced path %q, which contains a backslash", name, img.File)
		}
		parts := strings.Split(img.File, "/")
		if len(parts) != 3 {
			t.Errorf("filename %q produced path %q, want images/original/<name>", name, img.File)
		}
		if parts[2] == "" {
			t.Errorf("filename %q produced an empty file name", name)
		}
	}
}

func TestDocumentFileNameFollowsTheRecord(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	doc, err := store.UploadDocument(ctx, media.Document{Title: "Q3 draft", DownloadFilename: "draft-v2-final.pdf"}, strings.NewReader("pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if doc.DownloadFilename != "draft-v2-final.pdf" {
		t.Errorf("DownloadFilename = %q, want the uploaded name", doc.DownloadFilename)
	}

	// Renaming the record changes the download name and not the stored file.
	doc.DownloadFilename = "Annual Report 2025.pdf"
	doc.Title = "Annual Report 2025"
	if err := store.DB().Save(doc).Error; err != nil {
		t.Fatal(err)
	}
	got, err := store.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.File != doc.File {
		t.Errorf("the stored path changed on rename: %q vs %q", got.File, doc.File)
	}
	if name := store.DownloadNameForFile(ctx, got.File); name != "Annual Report 2025.pdf" {
		t.Errorf("DownloadNameForFile = %q, want the new name", name)
	}
}

func TestDownloadNameFallsBackToTheTitle(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "Team photo", OriginalFilename: "team.jpg"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if name := store.DownloadNameForFile(ctx, img.File); name != "Team photo" {
		t.Errorf("DownloadNameForFile = %q, want the record title", name)
	}
}
