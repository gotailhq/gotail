package media_test

import (
	"bytes"
	"context"
	"testing"

	"gotail.org/core/media"
	"gotail.org/internal/testutil"
)

// projectImage and projectDocument are a project's own media models.
type projectImage struct {
	media.Image
	Credit *string `json:"credit"`
}

func (projectImage) TableName() string { return "project_images" }

type projectDocument struct {
	media.Document
	Category *string `json:"category"`
}

func (projectDocument) TableName() string { return "project_documents" }

func registerMediaModels(t *testing.T) {
	t.Helper()
	media.RegisterImageModel(&projectImage{})
	media.RegisterDocumentModel(&projectDocument{})
	t.Cleanup(func() { media.RegisterImageModel(nil); media.RegisterDocumentModel(nil) })
}

func TestCustomMediaModelsRoundTrip(t *testing.T) {
	registerMediaModels(t)
	ctx := context.Background()
	db := testutil.NewTestDB(t, media.ImagePrototype(), &media.StoredRendition{}, &media.FormerFile{}, media.DocumentPrototype())
	store := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	if got := media.ImageTable(); got != "project_images" {
		t.Fatalf("ImageTable = %q", got)
	}
	if got := media.DocumentTable(); got != "project_documents" {
		t.Fatalf("DocumentTable = %q", got)
	}
	if _, ok := media.NewImage().(*projectImage); !ok {
		t.Fatalf("NewImage allocated %T", media.NewImage())
	}

	// Uploading records the project's row, with the base fields filled in.
	img, err := store.UploadImage(ctx, media.Image{Title: "Square", UploadedBy: 7}, bytes.NewReader(makeJPEG(t, 16, 16)))
	if err != nil {
		t.Fatal(err)
	}
	if img.ID == 0 || img.Width != 16 || img.MimeType != "image/jpeg" || img.UploadedBy != 7 {
		t.Fatalf("uploaded image = %+v", img)
	}

	m, err := store.ImageByID(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}
	pi, ok := m.(*projectImage)
	if !ok {
		t.Fatalf("ImageByID returned %T", m)
	}
	credit := "Someone"
	pi.Credit = &credit
	if err := store.DB().Save(pi).Error; err != nil {
		t.Fatal(err)
	}
	again, err := store.ImageByID(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.(*projectImage).Credit; got == nil || *got != "Someone" {
		t.Errorf("credit = %v", got)
	}
	if again.Base().Title != "Square" || again.Base().File != img.File {
		t.Errorf("base fields = %+v", again.Base())
	}

	// Renditions stay in the framework's own table.
	rd, err := store.MakeRendition(ctx, img.ID, "width-8")
	if err != nil {
		t.Fatalf("Rendition: %v", err)
	}
	if rd.ImageID != img.ID || rd.Width != 8 || rd.File == "" {
		t.Errorf("rendition = %+v", rd)
	}
	if cached, err := store.MakeRendition(ctx, img.ID, "width-8"); err != nil || cached.ID != rd.ID {
		t.Errorf("cached rendition = %+v, %v", cached, err)
	}

	imgs, _, err := store.ImagesPage(ctx, media.LibraryFilter{Query: "sq"})
	if err != nil || len(imgs) != 1 || imgs[0].ID != img.ID {
		t.Fatalf("ImagesPage = %+v, %v", imgs, err)
	}
	if other, _, err := store.ImagesPage(ctx, media.LibraryFilter{Query: "nope"}); err != nil || len(other) != 0 {
		t.Errorf("ImagesPage(nope) = %+v, %v", other, err)
	}
	if title := store.DownloadNameForFile(ctx, img.File); title != "Square" {
		t.Errorf("DownloadNameForFile = %q", title)
	}

	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetImage(ctx, img.ID); err == nil {
		t.Error("deleted image still readable")
	}
	if left, _, err := store.ImagesPage(ctx, media.LibraryFilter{}); err != nil || len(left) != 0 {
		t.Errorf("images after delete = %+v, %v", left, err)
	}

	doc, err := store.UploadDocument(ctx, media.Document{Title: "Handout", DownloadFilename: "handout.txt"}, bytes.NewReader([]byte("hello")))
	if err != nil {
		t.Fatal(err)
	}
	dm, err := store.DocumentByID(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	pd := dm.(*projectDocument)
	category := "Handouts"
	pd.Category = &category
	if err := store.DB().Save(pd).Error; err != nil {
		t.Fatal(err)
	}
	if got := (func() *string { m, _ := store.DocumentByID(ctx, doc.ID); return m.(*projectDocument).Category })(); got == nil || *got != "Handouts" {
		t.Errorf("category = %v", got)
	}
	docs, _, err := store.DocumentsPage(ctx, media.LibraryFilter{Query: "handout"})
	if err != nil || len(docs) != 1 || docs[0].ID != doc.ID {
		t.Fatalf("DocumentsPage = %+v, %v", docs, err)
	}
	if title := store.DownloadNameForFile(ctx, doc.File); title != "handout.txt" {
		t.Errorf("DownloadNameForFile(document) = %q", title)
	}
	if err := store.DeleteDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}

	if db.Migrator().HasTable("gotail_images") || db.Migrator().HasTable("gotail_documents") {
		t.Error("the built-in media tables were migrated alongside the project's models")
	}
}

func TestMediaModelRegistrationGuards(t *testing.T) {
	if !panics(func() { media.RegisterImageModel(&namelessImage{}) }) {
		t.Error("registering an image model without a table did not panic")
	}
	if !panics(func() { media.RegisterDocumentModel(&namelessDocument{}) }) {
		t.Error("registering a document model without a table did not panic")
	}

	// nil is the built-in model.
	media.RegisterImageModel(&media.Image{})
	media.RegisterDocumentModel(&media.Document{})
	media.RegisterImageModel(nil)
	media.RegisterDocumentModel(nil)
	if media.ImageTable() != "gotail_images" || media.DocumentTable() != "gotail_documents" {
		t.Errorf("tables = %q, %q", media.ImageTable(), media.DocumentTable())
	}
}

type (
	namelessImage    struct{ media.Image }
	namelessDocument struct{ media.Document }
)

func (*namelessImage) TableName() string    { return "" }
func (*namelessDocument) TableName() string { return "" }

func panics(fn func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	fn()
	return false
}
