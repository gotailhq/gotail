package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

// mediaImageFixture and mediaDocumentFixture are a project's own media models
// for this file: the framework's fields plus the ones the project adds. Credit is
// a plain string, so the form requires it; Licence is *string, so it is optional.
type mediaImageFixture struct {
	media.Image
	Credit  string  `json:"credit" label:"Credit" help:"Photographer or source"`
	Licence *string `json:"license"`
}

func (mediaImageFixture) TableName() string { return "test_media_images" }

type mediaDocumentFixture struct {
	media.Document
	Category *string `json:"category"`
}

func (mediaDocumentFixture) TableName() string { return "test_media_documents" }

// newMediaModelEnv is newEnv built on the project's media models instead of the
// built-in ones. The registrations are process-wide, so they are undone when the
// test ends.
func newMediaModelEnv(t *testing.T) *testEnv {
	t.Helper()
	media.RegisterImageModel(&mediaImageFixture{})
	media.RegisterDocumentModel(&mediaDocumentFixture{})
	t.Cleanup(media.ResetModels)

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, media.ImagePrototype(), &media.Rendition{},
		media.DocumentPrototype(), &auth.User{}, &versioning.Revision{}, &author{}, &testDirectSnippet{},
		&testSiteSettings{}, &testIconSettings{}, &testNoIconSettings{}, &testDirectSettings{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := audit.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}

	sessions := auth.NewStore(db, 0)
	enforcer := rbac.NewEnforcer()
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{"en": {"admin.save": "Save"}})
	srv := admin.NewServer(db, sessions, enforcer, pages, ms, catalog, "Test Site", nil, nil)

	if _, err := pages.EnsureAbstractRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	adminUser, err := auth.CreateSuperuser(db, "admin@test.dev", "pw-admin", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := sessions.Create(adminUser.ID, adminUser.Email, true)
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{server: srv, db: db, sessions: sessions, enforcer: enforcer, media: ms, catalog: catalog, admin: tok}
}

// uploadFile posts a multipart upload as the admin session and returns the id of
// the row the response describes.
func uploadFile(t *testing.T, env *testEnv, path, filename string, data []byte) uint {
	t.Helper()
	body, contentType := makeMultipart(filename, data)
	req := httptest.NewRequest("POST", path, body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", path, w.Code, w.Body.String())
	}
	var out map[string]map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("upload %s: %v", path, err)
	}
	for _, key := range []string{"image", "document"} {
		if row, ok := out[key]; ok {
			return uint(row["id"].(float64))
		}
	}
	t.Fatalf("upload %s: no row in %s", path, w.Body.String())
	return 0
}

// TestCustomMediaModelsThroughAdmin drives the image and document screens over a
// project's own media models: the API describes the fields they add, the edit
// screens save them into the project's tables, and the library reads them back.
func TestCustomMediaModelsThroughAdmin(t *testing.T) {
	env := newMediaModelEnv(t)
	ctx := context.Background()

	if !env.db.Migrator().HasTable("test_media_images") || env.db.Migrator().HasTable("images") {
		t.Fatal("images should live in test_media_images only")
	}

	// Upload: the record is written to the project's table, base fields filled in.
	imageID := uploadFile(t, env, "/admin/api/media/upload", "shot.jpg", makeJPEG(t, 12, 12))
	stored, err := env.media.ImageByID(ctx, imageID)
	if err != nil {
		t.Fatal(err)
	}
	img, ok := stored.(*mediaImageFixture)
	if !ok {
		t.Fatalf("stored image is %T", stored)
	}
	if img.Base().Title != "shot.jpg" || img.Base().Width != 12 {
		t.Errorf("base fields = %+v", img.Base())
	}
	// Renditions keep working with a custom image model, and declare nothing.
	rd, err := env.media.Rendition(ctx, imageID, "width-6")
	if err != nil || rd.ImageID != imageID || rd.Width != 6 {
		t.Fatalf("rendition = %+v, %v", rd, err)
	}

	mediaURL := fmt.Sprintf("/admin/api/media/%d", imageID)

	// The image screen's form: the base fields plus the project's own.
	w, out := doJSON(t, env, "GET", mediaURL, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %v", mediaURL, w.Code, out)
	}
	if got := fieldByName(t, out, "title")["value"]; got != "shot.jpg" {
		t.Errorf("title field = %v", got)
	}
	credit := fieldByName(t, out, "credit")
	if credit["label"] != "Credit" || credit["help_text"] != "Photographer or source" || credit["required"] != true {
		t.Errorf("credit field = %v", credit)
	}
	if licence := fieldByName(t, out, "license"); licence["required"] == true {
		t.Errorf("licence field = %v", licence)
	}

	// A required project field is enforced when the form submits it empty.
	w, out = doJSON(t, env, "PUT", mediaURL, env.admin, map[string]string{
		"title": "shot.jpg", "alt_text": "A red square", "credit": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("PUT without the project's required field: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "PUT", mediaURL, env.admin, map[string]string{
		"title": "Red square", "alt_text": "A red square", "credit": "Someone", "license": "CC0",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %s: %d %v", mediaURL, w.Code, out)
	}
	stored, err = env.media.ImageByID(ctx, imageID)
	if err != nil {
		t.Fatal(err)
	}
	img = stored.(*mediaImageFixture)
	if img.Credit != "Someone" || img.Licence == nil || *img.Licence != "CC0" {
		t.Errorf("custom fields = %q %v", img.Credit, img.Licence)
	}
	if img.Base().Title != "Red square" || img.Base().AltText != "A red square" {
		t.Errorf("base fields after update = %+v", img.Base())
	}

	// Clearing an optional project field works, because the screen submits the
	// whole form.
	w, _ = doJSON(t, env, "PUT", mediaURL, env.admin, map[string]string{
		"title": "Red square", "alt_text": "A red square", "credit": "Someone", "license": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT clearing the optional field: %d", w.Code)
	}
	stored, _ = env.media.ImageByID(ctx, imageID)
	if licence := stored.(*mediaImageFixture).Licence; licence != nil && *licence != "" {
		t.Errorf("licence after clearing = %v", *licence)
	}

	// The library's inline alt-text save sends one field: everything else stays
	// put, so it neither clears the project's fields nor trips its required ones.
	w, out = doJSON(t, env, "PUT", mediaURL, env.admin, map[string]string{"alt_text": "Updated alt"})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT alt text only: %d %v", w.Code, out)
	}
	stored, _ = env.media.ImageByID(ctx, imageID)
	img = stored.(*mediaImageFixture)
	if img.Base().AltText != "Updated alt" || img.Base().Title != "Red square" || img.Credit != "Someone" {
		t.Errorf("partial update changed more than alt text: %+v / %q", img.Base(), img.Credit)
	}
	// A title submitted empty is still refused: it is the image's one required
	// base field.
	if w, _ := doJSON(t, env, "PUT", mediaURL, env.admin, map[string]string{"title": ""}); w.Code != http.StatusBadRequest {
		t.Errorf("PUT with an empty title: %d", w.Code)
	}

	// The library lists the project's rows — the same endpoint image choosers use.
	_, out = doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
	if imgs := out["images"].([]any); len(imgs) != 1 || imgs[0].(map[string]any)["title"] != "Red square" {
		t.Errorf("media list = %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/media?q=Red", env.admin, nil)
	if asInt(out["total"]) != 1 {
		t.Errorf("media search = %v", out)
	}

	// Documents: the same arrangement.
	docID := uploadFile(t, env, "/admin/api/documents/upload", "handout.txt", []byte("hello"))
	docURL := fmt.Sprintf("/admin/api/documents/%d", docID)
	if _, ok := (func() media.DocumentModel { m, _ := env.media.DocumentByID(ctx, docID); return m })().(*mediaDocumentFixture); !ok {
		t.Fatal("document was not stored as the project's model")
	}
	w, out = doJSON(t, env, "GET", docURL, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %v", docURL, w.Code, out)
	}
	fieldByName(t, out, "category")
	w, out = doJSON(t, env, "PUT", docURL, env.admin, map[string]string{"title": "Handout", "category": "Contracts"})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %s: %d %v", docURL, w.Code, out)
	}
	storedDoc, err := env.media.DocumentByID(ctx, docID)
	if err != nil {
		t.Fatal(err)
	}
	doc := storedDoc.(*mediaDocumentFixture)
	if doc.Category == nil || *doc.Category != "Contracts" || doc.Base().Title != "Handout" {
		t.Errorf("document after update = %+v / %v", doc.Base(), doc.Category)
	}
	if err := env.media.DeleteDocument(ctx, docID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.media.DocumentByID(ctx, docID); err == nil {
		t.Error("deleted document still readable")
	}
}
