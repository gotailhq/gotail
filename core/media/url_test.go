package media_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/internal/testutil"
)

func newURLStore(t *testing.T) (*media.Store, media.StorageBackend) {
	t.Helper()
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{}, &media.Document{})
	storage := media.NewLocalBackend(t.TempDir())
	return media.NewStore(db, storage), storage
}

// TestURLCarriesTheFilename: the stored name — and therefore the URL — is the title the
// editor gave, or the name the file arrived under when there is no title, reduced to
// something a path can hold.
func TestURLCarriesTheFilename(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()

	img, err := store.UploadNamed(ctx, "Team photo", "Team Photo (final).JPG", bytes.NewReader(makeJPEG(t, 8, 8)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if img.File != "images/original/team-photo.jpg" {
		t.Errorf("stored path = %q, want the slug of the title and the sniffed type", img.File)
	}

	// Without a title there is nothing to name it after but the file itself.
	untitled, err := store.UploadNamed(ctx, "", "Team Photo (final).JPG", bytes.NewReader(makeJPEG(t, 8, 8)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if untitled.File != "images/original/team-photo-final.jpg" {
		t.Errorf("stored path = %q, want the slug of the filename", untitled.File)
	}
	// The URL is the stored path with the media prefix, and it resolves to the
	// file: no second name, no rule that could disagree with the first.
	if want := "/media/" + img.File; img.URL() != want {
		t.Errorf("URL = %q, want %q", img.URL(), want)
	}
	if exists, _ := storage.Exists(ctx, strings.TrimPrefix(img.URL(), "/media/")); !exists {
		t.Errorf("the URL names a file that is not stored: %q", img.URL())
	}

	doc, err := store.UploadDocument(ctx, "Report", "Annual Report 2025.pdf", strings.NewReader("pdf"), 0)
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

// TestUploadWithoutAFilenameGetsAGenericName: a caller with no filename to offer
// still gets a name rather than an empty stem, which would leave a file called
// ".jpg" and read as hidden.
func TestUploadWithoutAFilenameGetsAGenericName(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	img, err := store.Upload(ctx, "", bytes.NewReader(makeJPEG(t, 8, 8)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if img.File != "images/original/file.jpg" {
		t.Errorf("stored path = %q, want a generic name", img.File)
	}
}

// TestPathUnsafeFilenamesAreReducedToASlug: whatever a client sends as a filename
// becomes a slug before it can reach a path, so nothing it contains can survive as
// a path element.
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
		img, err := store.UploadNamed(ctx, "t", name, bytes.NewReader(makeJPEG(t, 8, 8)), 0)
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

// TestIdenticalUploadsWithTheSameNameShareOneFile: the name and the content both
// match, so there is one file. A different name over the same bytes is a separate
// file, which is the trade this scheme makes for having the name in the path.
func TestIdenticalUploadsWithTheSameNameShareOneFile(t *testing.T) {
	store, rec := newURLStore(t)
	ctx := context.Background()

	body := makeJPEG(t, 8, 8)
	first, err := store.UploadNamed(ctx, "one", "photo.jpg", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.UploadNamed(ctx, "one", "photo.jpg", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.File != second.File {
		t.Errorf("identical name and bytes stored twice: %q vs %q", first.File, second.File)
	}
	if first.ID == second.ID {
		t.Error("the two uploads should still be two records")
	}

	other, err := store.UploadNamed(ctx, "three", "different-name.jpg", bytes.NewReader(body), 0)
	if err != nil {
		t.Fatal(err)
	}
	if other.File == first.File {
		t.Error("a different filename should give a different stored name")
	}
	_ = rec
}

// TestDocumentFileNameFollowsTheRecord: a document's download name is the record's
// to change, which is the reason it is a column rather than being read back out of
// the stored path.
func TestDocumentFileNameFollowsTheRecord(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	doc, err := store.UploadDocument(ctx, "Q3 draft", "draft-v2-final.pdf", strings.NewReader("pdf"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if doc.DownloadFilename != "draft-v2-final.pdf" {
		t.Errorf("DownloadFilename = %q, want the uploaded name", doc.DownloadFilename)
	}

	// Renaming the record changes the download name and not the stored file.
	doc.DownloadFilename = "Annual Report 2025.pdf"
	doc.Title = "Annual Report 2025"
	if err := store.SaveDocument(ctx, doc); err != nil {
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

// TestDownloadNameFallsBackToTheTitle covers a record that has no download name of
// its own, so a download is never named by the hash.
func TestDownloadNameFallsBackToTheTitle(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()

	img, err := store.UploadNamed(ctx, "Team photo", "team.jpg", bytes.NewReader(makeJPEG(t, 8, 8)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if name := store.DownloadNameForFile(ctx, img.File); name != "Team photo" {
		t.Errorf("DownloadNameForFile = %q, want the record title", name)
	}
}
