package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotails/admin"
	"github.com/gotailhq/gotails/core/auth"
	"github.com/gotailhq/gotails/core/i18n"
	"github.com/gotailhq/gotails/core/media"
	"github.com/gotailhq/gotails/core/page"
	"github.com/gotailhq/gotails/core/rbac"
	"github.com/gotailhq/gotails/core/snippet"
	"github.com/gotailhq/gotails/core/streamfield"
	"github.com/gotailhq/gotails/core/streamfield/blocks"
	"github.com/gotailhq/gotails/core/versioning"
	"github.com/gotailhq/gotails/internal/testutil"
)

type testPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p testPage) ContentType() string          { return "test.TestPage" }
func (p testPage) AllowedParentTypes() []string { return nil }
func (p testPage) AllowedChildTypes() []string  { return nil }
func (p *testPage) GetBasePage() *page.BasePage { return &p.BasePage }

// The admin tests only exercise /admin/api/* routes, so the template path is
// never resolved.
func (p testPage) TemplatePath() string { return "" }

// streamBodySchema allows the two text blocks used by the revision tests.
type streamBodySchema struct{}

func (streamBodySchema) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.BlockQuoteBlock{}}
}

// testStreamPage carries a StreamField body so the revision flow can be
// exercised with block-level diffs.
type testStreamPage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[streamBodySchema] `json:"body"`
}

func (p testStreamPage) ContentType() string          { return "test.StreamPage" }
func (p testStreamPage) AllowedParentTypes() []string  { return nil }
func (p testStreamPage) AllowedChildTypes() []string   { return nil }
func (p *testStreamPage) GetBasePage() *page.BasePage  { return &p.BasePage }
func (p testStreamPage) TemplatePath() string         { return "" }

type author struct {
	ID   uint   `gorm:"primarykey"`
	Name string `gorm:"size:100" json:"name"`
	Bio  string `gorm:"type:text" json:"bio"`
}

func (author) TableName() string                  { return "test_authors" }
func (author) DisplayName() string                { return "Authors" }
func (a author) ListFields() []string             { return []string{"Name"} }
func (a author) SearchFields() []string           { return []string{"Name", "Bio"} }
func (a author) EditFields() []snippet.FieldGroup { return nil }

func TestMain(m *testing.M) {
	blocks.RegisterAll()
	page.ResetPageTypes()
	page.RegisterPageType(&testPage{})
	page.RegisterPageType(&testStreamPage{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(author{}, "", "")
	os.Exit(m.Run())
}

type testEnv struct {
	server *admin.Server
	db     *gorm.DB
	admin  string // session cookie for the superuser
	editor string // session cookie for an editor-role user
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{}, &auth.User{}, &versioning.Revision{}, &author{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}

	sessions := auth.NewStore(0)
	enforcer, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{"en": {"admin.save": "Save"}})

	srv := admin.NewServer(db, sessions, enforcer, pages, ms, catalog, "Test Site")

	// Abstract root page.
	ctx := context.Background()
	if _, err := pages.EnsureAbstractRoot(ctx); err != nil {
		t.Fatal(err)
	}

	adminUser, err := auth.CreateSuperuser(db, "admin@test.dev", "pw-admin", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	editorUser, err := auth.CreateSuperuser(db, "editor@test.dev", "pw-editor", "Ed", "Itor")
	if err != nil {
		t.Fatal(err)
	}
	if err := enforcer.AssignRole(fmt.Sprintf("user:%d", editorUser.ID), rbac.RoleEditor); err != nil {
		t.Fatal(err)
	}

	adminTok, err := sessions.Create(adminUser.ID, adminUser.Email, true)
	if err != nil {
		t.Fatal(err)
	}
	editorTok, err := sessions.Create(editorUser.ID, editorUser.Email, false)
	if err != nil {
		t.Fatal(err)
	}

	return &testEnv{server: srv, db: db, admin: adminTok, editor: editorTok}
}

// doJSON sends a request with an optional JSON body and returns the recorder
// plus the parsed JSON response (empty map for 204s).
func doJSON(t *testing.T, env *testEnv, method, path string, cookie string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader io.Reader = strings.NewReader("")
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	env.server.Engine().ServeHTTP(w, req)
	var out map[string]any
	if b := w.Body.String(); b != "" {
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatalf("non-JSON response from %s %s: %s", method, path, b)
		}
	}
	return w, out
}

// sessionCookie extracts the gotail_session cookie set by a login response.
func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	t.Fatalf("no %s cookie in response", auth.SessionCookieName)
	return ""
}

// fieldByName finds a FieldView entry in the "fields" array of out.
func fieldByName(t *testing.T, out map[string]any, name string) map[string]any {
	t.Helper()
	fields, ok := out["fields"].([]any)
	if !ok {
		t.Fatalf("response missing fields: %v", out)
	}
	for _, f := range fields {
		m, ok := f.(map[string]any)
		if ok && m["name"] == name {
			return m
		}
	}
	t.Fatalf("field %q not in %v", name, fields)
	return nil
}

func TestLoginAndDashboard(t *testing.T) {
	env := newEnv(t)

	// Unauthenticated API request -> 401.
	w, _ := doJSON(t, env, "GET", "/admin/api/dashboard", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth: %d", w.Code)
	}

	// Bad credentials -> 401 with the JSON error.
	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "wrong"})
	if w.Code != http.StatusUnauthorized || fmt.Sprint(out["error"]) != "Invalid credentials or inactive account." {
		t.Fatalf("bad login: %d %v", w.Code, out)
	}

	// Good credentials -> 200 and a session cookie.
	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "pw-admin"})
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	tok := sessionCookie(t, w)

	// /me returns the user and the site name.
	w, out = doJSON(t, env, "GET", "/admin/api/me", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me: %d %s", w.Code, w.Body.String())
	}
	user, _ := out["user"].(map[string]any)
	if fmt.Sprint(user["email"]) != "admin@test.dev" || fmt.Sprint(out["site_name"]) != "Test Site" {
		t.Fatalf("me: %v", out)
	}

	// Dashboard returns counts and the snippet table.
	w, out = doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard: %d %s", w.Code, w.Body.String())
	}
	snippets, _ := out["snippets"].([]any)
	found := false
	for _, s := range snippets {
		if fmt.Sprint(s.(map[string]any)["name"]) == "Authors" {
			found = true
		}
	}
	if !found {
		t.Errorf("dashboard missing snippet table: %v", out)
	}

	// The revision feed shows the page title (and id), not the content type.
	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/pages", tok, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage",
		"title": "Rev Feed Page", "slug": "rev-feed-page",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create for feed: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil)
	revRows, _ := out["revisions"].([]any)
	if len(revRows) != 1 {
		t.Fatalf("expected 1 revision row, got %d: %v", len(revRows), revRows)
	}
	row := revRows[0].(map[string]any)
	if fmt.Sprint(row["title"]) != "Rev Feed Page" || fmt.Sprint(row["page_id"]) == "" {
		t.Errorf("revision row = %v", row)
	}
	if _, has := row["content_type"]; has {
		t.Errorf("revision row still exposes content_type: %v", row)
	}
	if fmt.Sprint(row["created_at"]) == "" {
		t.Errorf("revision row missing created_at: %v", row)
	}
	if fmt.Sprint(row["created_by"]) != "Admin User" {
		t.Errorf("revision row author = %v, want Admin User: %v", row["created_by"], row)
	}
	if fmt.Sprint(row["status"]) != "draft" {
		t.Errorf("revision row status = %v, want draft (never published): %v", row["status"], row)
	}
}

func TestPagesCRUD(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}

	// New-page form offers parent options with plain numeric ids, and never
	// offers the hidden abstract root as a page type.
	w, out := doJSON(t, env, "GET", "/admin/api/pages/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new get: %d %s", w.Code, w.Body.String())
	}
	parentField := fieldByName(t, out, "parent")
	options, _ := parentField["options"].([]any)
	hasRoot := false
	for _, o := range options {
		if fmt.Sprint(o.(map[string]any)["value"]) == strconv.FormatUint(uint64(root.ID), 10) {
			hasRoot = true
		}
	}
	if !hasRoot {
		t.Fatalf("new form missing root parent option: %v", options)
	}
	typeField := fieldByName(t, out, "content_type")
	for _, o := range typeField["options"].([]any) {
		if fmt.Sprint(o.(map[string]any)["value"]) == "root.RootPage" {
			t.Fatalf("new form offers the abstract root type: %v", typeField)
		}
	}

	// Creating a page of the abstract root type is rejected.
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "root.RootPage", "title": "Bad", "slug": "bad"})
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "cannot be created") {
		t.Fatalf("create root type: %d %v", w.Code, out)
	}

	// Create page.
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "test.TestPage", "title": "Hello", "slug": "hello"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	idStr := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	var p page.BasePage
	if err := env.db.Where("slug = ?", "hello").First(&p).Error; err != nil {
		t.Fatal(err)
	}

	// Edit form renders with the body field and breadcrumbs.
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+idStr, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("edit get: %d %s", w.Code, w.Body.String())
	}
	fieldByName(t, out, "body") // panics via t.Fatal if missing
	pageObj, _ := out["page"].(map[string]any)
	crumbs, _ := pageObj["breadcrumbs"].([]any)
	if len(crumbs) == 0 {
		t.Fatalf("edit form missing breadcrumbs: %v", out)
	}

	// Edit saves body and title.
	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+idStr, env.admin,
		map[string]string{"title": "Hello", "slug": "hello", "body": "stream-json"})
	if w.Code != http.StatusOK {
		t.Fatalf("edit put: %d %v", w.Code, out)
	}
	if err := env.db.Where("slug = ?", "hello").First(&p).Error; err != nil {
		t.Fatal(err)
	}
	obj, err := page.MaterializePage(context.Background(), env.db, &p)
	if err != nil {
		t.Fatal(err)
	}
	tp, ok := obj.(*testPage)
	if !ok {
		t.Fatalf("materialized type = %T", obj)
	}
	if tp.Body != "stream-json" {
		t.Errorf("body = %q", tp.Body)
	}
	if p.Title != "Hello" {
		t.Errorf("title not persisted after edit: %q", p.Title)
	}

	// The hidden abstract root is not addressable from page routes.
	w, _ = doJSON(t, env, "GET", "/admin/api/pages/"+strconv.FormatUint(uint64(root.ID), 10), env.admin, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("root edit: %d, want 404", w.Code)
	}

	// Publish.
	w, out = doJSON(t, env, "POST", "/admin/api/pages/"+idStr+"/publish", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("publish: %d %v", w.Code, out)
	}
	var live page.BasePage
	if err := env.db.Where("slug = ?", "hello").First(&live).Error; err != nil {
		t.Fatal(err)
	}
	if !live.Live {
		t.Error("page not live after publish")
	}

	// Top-level list shows the top-level pages (children of the hidden root).
	w, out = doJSON(t, env, "GET", "/admin/api/pages", env.admin, nil)
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["title"]) != "Hello" {
		t.Fatalf("pages list: %v", rows)
	}

	// A page with children gets numchild > 0 in its parent's view.
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": idStr, "content_type": "test.TestPage", "title": "Child", "slug": "child"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create child: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages", env.admin, nil)
	rows = out["rows"].([]any)
	if int(rows[0].(map[string]any)["numchild"].(float64)) != 1 {
		t.Errorf("Hello row missing numchild: %v", rows)
	}

	// Drilling into Hello shows only its children, with breadcrumbs.
	w, out = doJSON(t, env, "GET", "/admin/api/pages?parent_id="+idStr, env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["title"]) != "Child" {
		t.Fatalf("hello section list: %v", rows)
	}
	crumbs = out["crumbs"].([]any)
	last := crumbs[len(crumbs)-1].(map[string]any)
	if fmt.Sprint(last["label"]) != "Hello" || last["last"] != true {
		t.Errorf("drill-down breadcrumbs wrong: %v", crumbs)
	}

	// Delete.
	w, _ = doJSON(t, env, "DELETE", "/admin/api/pages/"+idStr, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	_ = env.db.Model(&page.BasePage{}).Where("slug = ?", "hello").Count(&count).Error
	if count != 0 {
		t.Error("page still present after delete")
	}
}

func TestSitesManagement(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}
	// A real top-level page to point the site at.
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "test.TestPage", "title": "Home", "slug": "home"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create home: %d %v", w.Code, out)
	}
	homeID := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// Editor has no settings permissions: both view and edit are denied.
	w, _ = doJSON(t, env, "GET", "/admin/api/sites", env.editor, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("editor sites list: %d", w.Code)
	}
	w, _ = doJSON(t, env, "POST", "/admin/api/sites", env.editor, map[string]string{"hostname": "example.com", "root_page": homeID})
	if w.Code != http.StatusForbidden {
		t.Fatalf("editor site create: %d", w.Code)
	}

	// The hidden abstract root cannot be a site root.
	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "other.com", "root_page": strconv.FormatUint(uint64(root.ID), 10)})
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "cannot be a site root") {
		t.Fatalf("abstract root as site root: %d %v", w.Code, out)
	}

	// New-site form offers the root-page select.
	w, out = doJSON(t, env, "GET", "/admin/api/sites/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("site form: %d %s", w.Code, w.Body.String())
	}
	fieldByName(t, out, "root_page")

	// Admin creates a site pointing at the top-level page.
	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "example.com", "site_name": "Example", "root_page": homeID})
	if w.Code != http.StatusCreated {
		t.Fatalf("site create: %d %v", w.Code, out)
	}
	siteID := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// Duplicate hostname is rejected.
	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "example.com", "site_name": "Example", "root_page": homeID})
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "already exists") {
		t.Fatalf("duplicate site: %d %v", w.Code, out)
	}

	// Edit form returns the stored values.
	w, out = doJSON(t, env, "GET", "/admin/api/sites/"+siteID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("site edit get: %d %s", w.Code, w.Body.String())
	}
	if v := fieldByName(t, out, "hostname"); fmt.Sprint(v["value"]) != "example.com" {
		t.Errorf("site form hostname = %v", v)
	}

	// Edit renames the site.
	w, out = doJSON(t, env, "PUT", "/admin/api/sites/"+siteID, env.admin,
		map[string]string{"hostname": "example.com", "site_name": "Example Two", "root_page": homeID})
	if w.Code != http.StatusOK {
		t.Fatalf("site edit: %d %v", w.Code, out)
	}
	var s page.Site
	if err := env.db.Where("hostname = ?", "example.com").First(&s).Error; err != nil {
		t.Fatal(err)
	}
	if s.SiteName != "Example Two" {
		t.Errorf("site name = %q", s.SiteName)
	}

	// List shows the site with its root page title.
	w, out = doJSON(t, env, "GET", "/admin/api/sites", env.admin, nil)
	sites := out["sites"].([]any)
	if len(sites) != 1 || fmt.Sprint(sites[0].(map[string]any)["hostname"]) != "example.com" {
		t.Fatalf("sites list: %v", sites)
	}
	if fmt.Sprint(sites[0].(map[string]any)["root_page_title"]) != "Home" {
		t.Errorf("site root page title = %v", sites[0])
	}

	// Delete.
	w, _ = doJSON(t, env, "DELETE", "/admin/api/sites/"+siteID, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("site delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	_ = env.db.Model(&page.Site{}).Count(&count).Error
	if count != 0 {
		t.Error("site still present after delete")
	}
}

func TestSnippetCRUD(t *testing.T) {
	env := newEnv(t)

	// Create.
	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Jane", "bio": "Writer"})
	if w.Code != http.StatusCreated {
		t.Fatalf("snippet create: %d %v", w.Code, out)
	}
	idStr := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	var a author
	if err := env.db.First(&a).Error; err != nil {
		t.Fatal(err)
	}
	if a.Name != "Jane" || a.Bio != "Writer" {
		t.Errorf("snippet = %+v", a)
	}

	// New form offers the fields.
	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet new form: %d %s", w.Code, w.Body.String())
	}
	fieldByName(t, out, "name")
	bio := fieldByName(t, out, "bio")
	if fmt.Sprint(bio["kind"]) != "textarea" {
		t.Errorf("bio kind = %v", bio)
	}

	// List shows the row.
	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet list: %d %s", w.Code, w.Body.String())
	}
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Jane" {
		t.Fatalf("snippet list rows: %v", rows)
	}

	// Edit form returns the stored values.
	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors/"+idStr, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet edit get: %d %s", w.Code, w.Body.String())
	}
	if v := fieldByName(t, out, "name"); fmt.Sprint(v["value"]) != "Jane" {
		t.Errorf("snippet form name = %v", v)
	}

	// Edit.
	w, out = doJSON(t, env, "PUT", "/admin/api/snippets/test_authors/"+idStr, env.admin, map[string]string{"name": "Jane D", "bio": "Novelist"})
	if w.Code != http.StatusOK {
		t.Fatalf("snippet edit: %d %v", w.Code, out)
	}
	_ = env.db.First(&a).Error
	if a.Name != "Jane D" || a.Bio != "Novelist" {
		t.Errorf("edited snippet = %+v", a)
	}

	// Delete.
	w, _ = doJSON(t, env, "DELETE", "/admin/api/snippets/test_authors/"+idStr, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("snippet delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	_ = env.db.Model(&author{}).Count(&count).Error
	if count != 0 {
		t.Error("snippet still present after delete")
	}
}

func TestMediaUploadAndDelete(t *testing.T) {
	env := newEnv(t)

	// Build a multipart upload with a real JPEG.
	body, contentType := makeMultipart("pic.jpg", makeJPEG(t, 8, 8))
	req := httptest.NewRequest("POST", "/admin/api/media/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w := httptest.NewRecorder()
	env.server.Engine().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	imgOut, _ := out["image"].(map[string]any)
	if fmt.Sprint(imgOut["title"]) != "pic.jpg" {
		t.Errorf("title = %v", imgOut)
	}

	var img media.Image
	if err := env.db.First(&img).Error; err != nil {
		t.Fatal(err)
	}
	if img.Title != "pic.jpg" {
		t.Errorf("title = %q", img.Title)
	}

	// List shows it.
	w, out = doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("media list: %d %s", w.Code, w.Body.String())
	}
	images := out["images"].([]any)
	if len(images) != 1 || fmt.Sprint(images[0].(map[string]any)["title"]) != "pic.jpg" {
		t.Fatalf("media list images: %v", images)
	}

	// Delete.
	w, _ = doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/media/%d", img.ID), env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("media delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	_ = env.db.Model(&media.Image{}).Count(&count).Error
	if count != 0 {
		t.Error("image still present after delete")
	}
}

func TestRBACDeniesEditorFromUsers(t *testing.T) {
	env := newEnv(t)
	w, _ := doJSON(t, env, "GET", "/admin/api/users", env.editor, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("editor on /admin/api/users: %d", w.Code)
	}
	// Editor can still list pages.
	w, _ = doJSON(t, env, "GET", "/admin/api/pages", env.editor, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("editor pages list: %d", w.Code)
	}
}

func TestUsersManagement(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin,
		map[string]string{"email": "new@test.dev", "password": "secret123", "first_name": "New", "last_name": "User"})
	if w.Code != http.StatusCreated {
		t.Fatalf("user create: %d %v", w.Code, out)
	}
	var u auth.User
	if err := env.db.Where("email = ?", "new@test.dev").First(&u).Error; err != nil {
		t.Fatal(err)
	}

	// Toggle active off.
	w, out = doJSON(t, env, "POST", fmt.Sprintf("/admin/api/users/%d/toggle-active", u.ID), env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("toggle: %d %v", w.Code, out)
	}
	_ = env.db.First(&u, u.ID).Error
	if u.IsActive {
		t.Error("user still active after toggle")
	}

	// Inactive user cannot authenticate.
	w, out = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "new@test.dev", "password": "secret123"})
	if w.Code != http.StatusUnauthorized || fmt.Sprint(out["error"]) != "Invalid credentials or inactive account." {
		t.Fatalf("inactive login: %d %v", w.Code, out)
	}
}

// makeJPEG returns a solid red w×h JPEG.
func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestPageSlugChangeRewritesPaths verifies that renaming a page's slug via
// the API rewrites the materialized paths of the page and its descendants
// (regression for the detached-copy SavePage bug).
func TestPageSlugChangeRewritesPaths(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}

	// Parent, then a child under it.
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "test.TestPage", "title": "Hello", "slug": "hello"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create parent: %d %v", w.Code, out)
	}
	parentID := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": parentID, "content_type": "test.TestPage", "title": "Kid", "slug": "kid"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create child: %d %v", w.Code, out)
	}

	// Rename the parent's slug.
	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+parentID, env.admin,
		map[string]string{"title": "Hello", "slug": "renamed", "body": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %v", w.Code, out)
	}

	var got page.BasePage
	if err := env.db.Where("id = ?", parentID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if string(got.Path) != "root.renamed" || string(got.URLPath) != "root.renamed" {
		t.Errorf("parent path = %q url = %q, want root.renamed", got.Path, got.URLPath)
	}
	var child page.BasePage
	if err := env.db.Where("slug = ?", "kid").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if string(child.Path) != "root.renamed.kid" || string(child.URLPath) != "root.renamed.kid" {
		t.Errorf("child path = %q url = %q, want root.renamed.kid", child.Path, child.URLPath)
	}
}

// makeMultipart builds a multipart/form-data body with one file field.
func makeMultipart(filename string, data []byte) (io.Reader, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		panic(err)
	}
	if _, err := fw.Write(data); err != nil {
		panic(err)
	}
	if err := mw.Close(); err != nil {
		panic(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestSetupFlow(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{}, &auth.User{}, &versioning.Revision{})

	sessions := auth.NewStore(0)
	enforcer, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{"en": {}})

	srv := admin.NewServer(db, sessions, enforcer, pages, ms, catalog, "Test Site")
	srv.SetSetupToken("tok-123")
	e := srv.Engine()

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/admin/api/setup", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		e.ServeHTTP(w, req)
		return w
	}

	// A wrong token is a plain 404 (the endpoint does not advertise itself).
	w := post(`{"token":"wrong","email":"a@b.c","password":"pw"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("bad token: %d (want 404)", w.Code)
	}

	// Missing email/password is a 400.
	w = post(`{"token":"tok-123"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing fields: %d (want 400)", w.Code)
	}

	// Valid token creates the first superuser and clears the token.
	w = post(`{"token":"tok-123","email":"admin@test.dev","password":"pw","first_name":"Admin","last_name":"User"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("setup post: %d %s", w.Code, w.Body.String())
	}
	var n int64
	if err := db.Model(&auth.User{}).Where("is_superuser = ?", true).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("superuser count = %d (want 1)", n)
	}

	// Setup is one-shot: the same token now 404s.
	w = post(`{"token":"tok-123","email":"other@test.dev","password":"pw"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("post-setup: %d (want 404)", w.Code)
	}
}
