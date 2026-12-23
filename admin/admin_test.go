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

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

// A plain string field is required, so Body is *string to allow an empty one.
type testPage struct {
	page.BasePage `gorm:"embedded"`
	Body          *string `json:"body"`
}

func (p testPage) ContentType() string          { return "test.TestPage" }
func (p testPage) AllowedParentTypes() []string { return nil }
func (p testPage) AllowedChildTypes() []string  { return nil }

func (p testPage) TemplatePath() string { return "" }

type streamBodySchema struct{}

func (streamBodySchema) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.BlockQuoteBlock{}}
}

type testStreamPage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[streamBodySchema] `json:"body"`
}

func (p testStreamPage) ContentType() string          { return "test.StreamPage" }
func (p testStreamPage) AllowedParentTypes() []string { return nil }
func (p testStreamPage) AllowedChildTypes() []string  { return nil }
func (p testStreamPage) TemplatePath() string         { return "" }

// reqPage has a required field and a float field.
type reqPage struct {
	page.BasePage `gorm:"embedded"`
	Headline      string  `json:"headline"`
	Rating        float64 `json:"rating"`
}

func (p reqPage) ContentType() string          { return "test.ReqPage" }
func (p reqPage) AllowedParentTypes() []string { return nil }
func (p reqPage) AllowedChildTypes() []string  { return nil }
func (p reqPage) TemplatePath() string         { return "" }

// author leaves Active out of its panels, so the form hides it.
type author struct {
	ID     uint    `gorm:"primarykey"`
	Name   string  `gorm:"size:100" json:"name" label:"Full name"`
	Bio    *string `gorm:"type:text" json:"bio" help:"Short biography"`
	Active bool    `json:"active"`
}

func (author) TableName() string        { return "test_authors" }
func (author) DisplayName() string      { return "Authors" }
func (a author) ListFields() []string   { return []string{"Name"} }
func (a author) SearchFields() []string { return []string{"Name", "Bio"} }
func (a author) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "Author", Fields: []string{"Name", "Bio"}}}
}
func (author) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

func (author) Defaults() map[string]any { return map[string]any{"bio": "Default bio"} }

type testSiteSettings struct {
	ID           uint    `gorm:"primarykey"`
	ContactEmail string  `gorm:"size:255" json:"contact_email"`
	FooterText   *string `gorm:"type:text" json:"footer_text"`
	Enabled      bool    `json:"enabled"`
}

func (testSiteSettings) TableName() string   { return "test_site_settings" }
func (testSiteSettings) DisplayName() string { return "Test site settings" }

func (testSiteSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{Description: "Test settings for the admin suite"}
}

func (testSiteSettings) Defaults() map[string]any {
	return map[string]any{"enabled": true, "footer_text": "Default footer"}
}

type testIconSettings struct {
	ID uint `gorm:"primarykey"`
}

func (testIconSettings) TableName() string   { return "test_icon_settings" }
func (testIconSettings) DisplayName() string { return "Test icon settings" }

func (testIconSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{Icon: "test/icon.png", Description: "With a custom icon"}
}
func (testIconSettings) Defaults() map[string]any { return nil }

type testNoIconSettings struct {
	ID uint `gorm:"primarykey"`
}

func (testNoIconSettings) TableName() string   { return "test_no_icon_settings" }
func (testNoIconSettings) DisplayName() string { return "Test no-icon settings" }

func (testNoIconSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{DisableIcon: true, Description: "Icon disabled"}
}
func (testNoIconSettings) Defaults() map[string]any { return nil }

type testDirectSnippet struct {
	ID   uint   `gorm:"primarykey"`
	Name string `gorm:"size:100" json:"name"`
}

func (testDirectSnippet) TableName() string                  { return "test_direct_snippets" }
func (testDirectSnippet) DisplayName() string                { return "Direct snippets" }
func (a testDirectSnippet) ListFields() []string             { return []string{"Name"} }
func (a testDirectSnippet) SearchFields() []string           { return []string{"Name"} }
func (a testDirectSnippet) EditFields() []snippet.FieldGroup { return nil }

func (testDirectSnippet) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{Direct: true}
}
func (testDirectSnippet) Defaults() map[string]any { return nil }

type testDirectSettings struct {
	ID uint `gorm:"primarykey"`
}

func (testDirectSettings) TableName() string   { return "test_direct_settings" }
func (testDirectSettings) DisplayName() string { return "Test direct settings" }

func (testDirectSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{Direct: true, Description: "Moved to the sidebar"}
}
func (testDirectSettings) Defaults() map[string]any { return nil }

func TestMain(m *testing.M) {
	blocks.RegisterAll()
	page.ResetPageTypes()
	page.RegisterPageType(&testPage{})
	page.RegisterPageType(&testStreamPage{})
	page.RegisterPageType(&reqPage{})
	page.RegisterPageType(&panelledPage{})
	page.RegisterPageType(&promoteOnlyPage{})
	page.RegisterPageType(&hidingPage{})
	page.RegisterPageType(&productPage{})
	page.RegisterPageType(&catalogPage{})
	page.RegisterPageType(&leafPage{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(author{})
	snippet.RegisterSnippet(testDirectSnippet{})
	snippet.RegisterSnippet(testProduct{})
	snippet.RegisterSnippet(shelf{})
	snippet.RegisterSnippet(book{})
	snippet.RegisterSnippet(event{})
	setting.ResetSettings()
	setting.RegisterSetting(testSiteSettings{})
	setting.RegisterSetting(testIconSettings{})
	setting.RegisterSetting(testNoIconSettings{})
	setting.RegisterSetting(testDirectSettings{})
	setting.RegisterSetting(fieldSettings{})
	os.Exit(m.Run())
}

type testEnv struct {
	server   *admin.Server
	db       *gorm.DB
	sessions *auth.Store
	enforcer *rbac.Enforcer
	media    *media.Store
	admin    string // session cookie for the superuser
	editor   string // session cookie for an editor-role user
}

// setMaxUploadSize sets the limit on both sides that enforce it.
func (e *testEnv) setMaxUploadSize(n int64) {
	e.media.SetMaxUploadSize(n)
	e.server.SetMaxUploadSize(n)
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	t.Parallel()
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{}, &media.Document{}, &auth.User{}, &versioning.Revision{}, &search.ContentIndex{}, &redirect.Redirect{}, &author{}, &testDirectSnippet{}, &testProduct{}, &testSiteSettings{}, &testIconSettings{}, &testNoIconSettings{}, &testDirectSettings{}, &fieldSettings{}, &shelf{}, &book{}, &event{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := audit.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}

	sessions := auth.NewStore(db, testutil.SecretKey, 0)
	enforcer := rbac.NewEnforcer()
	pages := page.NewStore(db)
	pages.SetBaseURL("https://main.test")
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	srv := admin.NewServer(db, sessions, enforcer, pages, ms, "Test Site",
		search.NewIndexer(page.NewStore(db), search.NewSimpleBackend(db)), redirect.NewStore(db))

	ctx := context.Background()
	if _, err := pages.EnsureAbstractRoot(ctx); err != nil {
		t.Fatal(err)
	}

	adminUser, err := auth.CreateSuperuser(db, "admin@test.dev", "pw-admin", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	// Not CreateSuperuser: a superuser has every permission, whatever its group.
	editorUser, err := createAccount(db, "editor@test.dev", "pw-editor", "Ed", "Itor", rbac.RoleEditor)
	if err != nil {
		t.Fatal(err)
	}

	adminTok, err := sessions.Create(adminUser.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	editorTok, err := sessions.Create(editorUser.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	return &testEnv{server: srv, db: db, sessions: sessions, enforcer: enforcer, media: ms, admin: adminTok, editor: editorTok}
}

// createAccount makes an ordinary account, not a superuser, in the given group.
func createAccount(db *gorm.DB, email, password, firstName, lastName, role string) (*auth.User, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	u := auth.NewUser()
	b := u.Base()
	b.Email = email
	b.PasswordHash = hash
	b.FirstName = firstName
	b.LastName = lastName
	b.IsActive = true
	b.Role = role
	if err := auth.NewUserStore(db).Create(context.Background(), u); err != nil {
		return nil, err
	}
	return b, nil
}

// restart rebuilds the server and the session store on the same database.
func (e *testEnv) restart(t *testing.T) {
	t.Helper()
	e.sessions = auth.NewStore(e.db, testutil.SecretKey, 0)
	e.server = admin.NewServer(e.db, e.sessions, e.enforcer, page.NewStore(e.db), e.media, "Test Site",
		search.NewIndexer(page.NewStore(e.db), search.NewSimpleBackend(e.db)), redirect.NewStore(e.db))
}

// doJSON sends a request with an optional JSON body and returns the parsed response.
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
	env.server.Handler().ServeHTTP(w, req)
	var out map[string]any
	if b := w.Body.String(); b != "" {
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatalf("non-JSON response from %s %s: %s", method, path, b)
		}
	}
	return w, out
}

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

	w, _ := doJSON(t, env, "GET", "/admin/api/dashboard", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth: %d", w.Code)
	}

	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "wrong"})
	if w.Code != http.StatusUnauthorized || fmt.Sprint(out["error"]) != "Invalid credentials or inactive account." {
		t.Fatalf("bad login: %d %v", w.Code, out)
	}

	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "pw-admin"})
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	tok := sessionCookie(t, w)

	w, out = doJSON(t, env, "GET", "/admin/api/me", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me: %d %s", w.Code, w.Body.String())
	}
	user, _ := out["user"].(map[string]any)
	if fmt.Sprint(user["email"]) != "admin@test.dev" || fmt.Sprint(out["site_name"]) != "Test Site" {
		t.Fatalf("me: %v", out)
	}
	if fmt.Sprint(user["first_name"]) != "Admin" || fmt.Sprint(user["last_name"]) != "User" {
		t.Errorf("me name = %v %v", user["first_name"], user["last_name"])
	}

	w, out = doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard: %d %s", w.Code, w.Body.String())
	}
	snippets, _ := out["snippets"].([]any)
	found := false
	for _, s := range snippets {
		name := fmt.Sprint(s.(map[string]any)["name"])
		if name == "Authors" {
			found = true
		}
		if name == "Direct snippets" {
			t.Errorf("direct snippet type must not appear in the dashboard snippets section: %v", out)
		}
	}
	if !found {
		t.Errorf("dashboard missing snippet table: %v", out)
	}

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
	for _, key := range []string{"content_type", "comment"} {
		if _, has := row[key]; has {
			t.Errorf("revision row exposes %s: %v", key, row)
		}
	}
	if at, _ := row["created_at"].(string); at == "" {
		t.Errorf("revision row missing created_at: %v", row)
	}
	if fmt.Sprint(row["created_by"]) != "Admin User" {
		t.Errorf("revision row author = %v, want Admin User: %v", row["created_by"], row)
	}
	if fmt.Sprint(row["status"]) != "draft" {
		t.Errorf("revision row status = %v, want draft (never published): %v", row["status"], row)
	}
	if w, _ = doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%v/publish", row["page_id"]), tok, nil); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	_, out = doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil)
	if row = out["revisions"].([]any)[0].(map[string]any); row["status"] != "published" {
		t.Errorf("revision row status after publishing = %v", row["status"])
	}
}

func TestPagesCRUD(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}

	// The parent is a page chooser, because a select would have to carry the whole tree.
	w, out := doJSON(t, env, "GET", "/admin/api/pages/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new get: %d %s", w.Code, w.Body.String())
	}
	parentField := fieldByName(t, out, "parent")
	if fmt.Sprint(parentField["kind"]) != "page" {
		t.Fatalf("parent field kind = %v, want a page chooser", parentField["kind"])
	}
	if opts, ok := parentField["options"].([]any); ok && len(opts) > 0 {
		t.Fatalf("parent chooser should carry no options: %v", opts)
	}
	typeField := fieldByName(t, out, "content_type")
	for _, o := range typeField["options"].([]any) {
		if fmt.Sprint(o.(map[string]any)["value"]) == "root.RootPage" {
			t.Fatalf("new form offers the abstract root type: %v", typeField)
		}
	}

	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "root.RootPage", "title": "Bad", "slug": "bad"})
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "cannot be created") {
		t.Fatalf("create root type: %d %v", w.Code, out)
	}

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

	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+idStr, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("edit get: %d %s", w.Code, w.Body.String())
	}
	fieldByName(t, out, "body") // fails the test if missing
	if got := fmt.Sprint(out["crumbs"]); got != "[map[label:Pages url:/pages] map[label:Hello url:/pages?section="+idStr+"]]" {
		t.Errorf("breadcrumbs: %s", got)
	}
	if got, _ := out["page"].(map[string]any); got["title"] != "Hello" || got["type_label"] != "Test page" || got["live"] != false {
		t.Errorf("the page of the edit form: %v", got)
	}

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
	if tp.Body == nil || *tp.Body != "stream-json" {
		t.Errorf("body = %v", tp.Body)
	}
	if p.Title != "Hello" {
		t.Errorf("title not persisted after edit: %q", p.Title)
	}

	// The hidden abstract root is not addressable from page routes.
	w, _ = doJSON(t, env, "GET", "/admin/api/pages/"+strconv.FormatUint(uint64(root.ID), 10), env.admin, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("root edit: %d, want 404", w.Code)
	}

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

	w, out = doJSON(t, env, "GET", "/admin/api/pages", env.admin, nil)
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["title"]) != "Hello" {
		t.Fatalf("pages list: %v", rows)
	}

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

	w, out = doJSON(t, env, "GET", "/admin/api/pages?parent_id="+idStr, env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["title"]) != "Child" {
		t.Fatalf("hello section list: %v", rows)
	}
	if got := fmt.Sprint(out["crumbs"]); got != "[map[label:Pages url:/pages] map[label:Hello url:/pages?section="+idStr+"]]" {
		t.Errorf("the breadcrumbs of a section: %s", got)
	}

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

	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "other.com", "root_page": strconv.FormatUint(uint64(root.ID), 10)})
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "cannot be a site root") {
		t.Fatalf("abstract root as site root: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/sites/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("site form: %d %s", w.Code, w.Body.String())
	}
	rootField := fieldByName(t, out, "root_page")
	if fmt.Sprint(rootField["kind"]) != "page" {
		t.Errorf("root_page kind = %v, want page", rootField["kind"])
	}
	if opts, _ := rootField["options"].([]any); len(opts) != 0 {
		t.Errorf("the root-page chooser carries %d options", len(opts))
	}

	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "example.com", "site_name": "Example", "root_page": homeID})
	if w.Code != http.StatusCreated {
		t.Fatalf("site create: %d %v", w.Code, out)
	}
	siteID := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "example.com", "site_name": "Example", "root_page": homeID})
	if w.Code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "already uses") {
		t.Fatalf("duplicate site: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/sites/"+siteID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("site edit get: %d %s", w.Code, w.Body.String())
	}
	if v := fieldByName(t, out, "hostname"); fmt.Sprint(v["value"]) != "example.com" {
		t.Errorf("site form hostname = %v", v)
	}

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

	w, out = doJSON(t, env, "GET", "/admin/api/sites", env.admin, nil)
	sites := out["sites"].([]any)
	if len(sites) != 1 || fmt.Sprint(sites[0].(map[string]any)["hostname"]) != "example.com" {
		t.Fatalf("sites list: %v", sites)
	}
	if fmt.Sprint(sites[0].(map[string]any)["root_page_title"]) != "Home" {
		t.Errorf("site root page title = %v", sites[0])
	}

	w, _ = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]string{"hostname": "shop.example.com", "root_page": homeID, "is_default_site": "1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("a second site: %d %s", w.Code, w.Body.String())
	}
	w, _ = doJSON(t, env, "DELETE", "/admin/api/sites/"+siteID, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("site delete: %d %s", w.Code, w.Body.String())
	}
	var left []page.Site
	env.db.Find(&left)
	if len(left) != 1 || left[0].Hostname != "shop.example.com" || !left[0].IsDefaultSite {
		t.Errorf("after the delete there are %+v", left)
	}
}

func TestSnippetCRUD(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Jane", "bio": "Writer"})
	if w.Code != http.StatusCreated {
		t.Fatalf("snippet create: %d %v", w.Code, out)
	}
	idStr := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	var a author
	if err := env.db.First(&a).Error; err != nil {
		t.Fatal(err)
	}
	if a.Name != "Jane" || a.Bio == nil || *a.Bio != "Writer" {
		t.Errorf("snippet = %+v", a)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet new form: %d %s", w.Code, w.Body.String())
	}
	fields := out["fields"].([]any)
	if len(fields) != 2 || fields[0].(map[string]any)["name"] != "name" || fields[1].(map[string]any)["name"] != "bio" {
		t.Errorf("form fields = %v", fields)
	}
	name := fieldByName(t, out, "name")
	if fmt.Sprint(name["group"]) != "Author" {
		t.Errorf("name group = %v", name)
	}
	bio := fieldByName(t, out, "bio")
	if fmt.Sprint(bio["kind"]) != "textarea" {
		t.Errorf("bio kind = %v", bio)
	}
	if fmt.Sprint(name["label"]) != "Full name" {
		t.Errorf("name label = %v", name)
	}
	if fmt.Sprint(bio["help_text"]) != "Short biography" {
		t.Errorf("bio help_text = %v", bio)
	}
	if fmt.Sprint(bio["value"]) != "Default bio" {
		t.Errorf("bio default = %v, want %q", bio["value"], "Default bio")
	}
	if _, has := name["required"]; !has {
		t.Errorf("name should be marked required: %v", name)
	}
	if _, has := bio["required"]; has {
		t.Errorf("bio should not be marked required: %v", bio)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet list: %d %s", w.Code, w.Body.String())
	}
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Jane" {
		t.Fatalf("snippet list rows: %v", rows)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors/"+idStr, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet edit get: %d %s", w.Code, w.Body.String())
	}
	if v := fieldByName(t, out, "name"); fmt.Sprint(v["value"]) != "Jane" {
		t.Errorf("snippet form name = %v", v)
	}

	w, out = doJSON(t, env, "PUT", "/admin/api/snippets/test_authors/"+idStr, env.admin, map[string]string{"name": "Jane D", "bio": "Novelist"})
	if w.Code != http.StatusOK {
		t.Fatalf("snippet edit: %d %v", w.Code, out)
	}
	_ = env.db.First(&a).Error
	if a.Name != "Jane D" || a.Bio == nil || *a.Bio != "Novelist" {
		t.Errorf("edited snippet = %+v", a)
	}

	w, out = doJSON(t, env, "PUT", "/admin/api/snippets/test_authors/"+idStr, env.admin, map[string]string{"name": "", "bio": "Novelist"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty required name should 400: %d %v", w.Code, out)
	}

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

func TestPageRequiredField(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.ReqPage",
		"title": "Req Page", "slug": "req-page",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("page create: %d %s", w.Code, w.Body.String())
	}
	idStr := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+idStr, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("page get: %d %s", w.Code, w.Body.String())
	}
	h := fieldByName(t, out, "headline")
	if _, has := h["required"]; !has {
		t.Errorf("headline should be marked required: %v", h)
	}

	r := fieldByName(t, out, "rating")
	if fmt.Sprint(r["kind"]) != "number" {
		t.Errorf("rating kind = %v", r)
	}

	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+idStr, env.admin, map[string]string{
		"title": "Req Page", "slug": "req-page",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty headline should 400: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+idStr, env.admin, map[string]string{
		"title": "Req Page", "slug": "req-page", "headline": "Hello", "rating": "3.5",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("page update: %d %v", w.Code, out)
	}
	// The type's own fields are in a table of their own.
	var p page.BasePage
	if err := env.db.Where("slug = ?", "req-page").First(&p).Error; err != nil {
		t.Fatal(err)
	}
	obj, err := page.MaterializePage(context.Background(), env.db, &p)
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := obj.(*reqPage)
	if !ok {
		t.Fatalf("materialized type = %T", obj)
	}
	if rp.Rating != 3.5 {
		t.Errorf("rating = %v, want 3.5", rp.Rating)
	}
}

func TestMediaUploadAndDelete(t *testing.T) {
	env := newEnv(t)

	body, contentType := makeMultipart("pic.jpg", makeJPEG(t, 8, 8))
	req := httptest.NewRequest("POST", "/admin/api/media/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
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

	w, out = doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("media list: %d %s", w.Code, w.Body.String())
	}
	images := out["images"].([]any)
	if len(images) != 1 || fmt.Sprint(images[0].(map[string]any)["title"]) != "pic.jpg" {
		t.Fatalf("media list images: %v", images)
	}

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

	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", u.ID), env.admin, map[string]string{"is_active": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("deactivate: %d %v", w.Code, out)
	}
	_ = env.db.First(&u, u.ID).Error
	if u.IsActive {
		t.Error("user still active after the update")
	}

	w, out = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "new@test.dev", "password": "secret123"})
	if w.Code != http.StatusUnauthorized || fmt.Sprint(out["error"]) != "Invalid credentials or inactive account." {
		t.Fatalf("inactive login: %d %v", w.Code, out)
	}
}

func findUserField(t *testing.T, out map[string]any, name string) map[string]any {
	t.Helper()
	fields, _ := out["fields"].([]any)
	for _, f := range fields {
		m, _ := f.(map[string]any)
		if fmt.Sprint(m["name"]) == name {
			return m
		}
	}
	t.Fatalf("field %q missing from form: %v", name, out["fields"])
	return nil
}

func TestUserProfileRolesAndGuards(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/users/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new user form: %d %v", w.Code, out)
	}
	role := findUserField(t, out, "role")
	opts, _ := role["options"].([]any)
	if len(opts) != len(rbac.RoleNames())+1 {
		t.Fatalf("role options = %d, want %d (groups + none)", len(opts), len(rbac.RoleNames())+1)
	}
	first, _ := opts[0].(map[string]any)
	if fmt.Sprint(first["value"]) != "" {
		t.Errorf("first role option = %v, want the role-less choice", first)
	}
	var described bool
	for _, o := range opts[1:] {
		m, _ := o.(map[string]any)
		if strings.Contains(fmt.Sprint(m["label"]), "—") {
			described = true
		}
	}
	if !described {
		t.Errorf("role option labels lack a description: %v", opts)
	}
	if pw := findUserField(t, out, "password"); pw["required"] != true {
		t.Error("password should be required when creating an account")
	}

	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "reader@test.dev", "password": "pw-reader", "first_name": "Rea", "last_name": "Der",
		"role": rbac.RoleViewer, "is_active": "1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %v", w.Code, out)
	}
	var reader auth.User
	if err := env.db.Where("email = ?", "reader@test.dev").First(&reader).Error; err != nil {
		t.Fatal(err)
	}
	if reader.Role != rbac.RoleViewer {
		t.Errorf("stored role = %q, want %q", reader.Role, rbac.RoleViewer)
	}

	w, out = doJSON(t, env, "GET", fmt.Sprintf("/admin/api/users/%d", reader.ID), env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("user detail: %d %v", w.Code, out)
	}
	detail, _ := out["user"].(map[string]any)
	if detail["is_self"] == true {
		t.Error("another account reported as self")
	}
	if fmt.Sprint(detail["role"]) != rbac.RoleViewer {
		t.Errorf("detail role = %v", detail["role"])
	}
	sel := findUserField(t, out, "role")
	selOpts, _ := sel["options"].([]any)
	selected := ""
	for _, o := range selOpts {
		m, _ := o.(map[string]any)
		if m["selected"] == true {
			selected = fmt.Sprint(m["value"])
		}
	}
	if selected != rbac.RoleViewer {
		t.Errorf("preselected role = %q, want %q", selected, rbac.RoleViewer)
	}
	if pw := findUserField(t, out, "password"); pw["required"] == true {
		t.Error("password should be optional when editing")
	}

	// A blank password must keep the stored one.
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", reader.ID), env.admin, map[string]string{
		"email": "reader@test.dev", "first_name": "Reader", "last_name": "Two",
		"role": rbac.RoleEditor, "is_active": "1", "password": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update user: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "reader@test.dev", "password": "pw-reader"})
	if w.Code != http.StatusOK {
		t.Fatalf("blank password changed the stored one: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", reader.ID), env.admin, map[string]string{
		"email": "reader@test.dev", "first_name": "Reader", "last_name": "Two",
		"role": rbac.RoleEditor, "is_active": "1", "password": "pw-changed",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("password update: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "reader@test.dev", "password": "pw-reader"}); w.Code != http.StatusUnauthorized {
		t.Errorf("old password still works: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "reader@test.dev", "password": "pw-changed"}); w.Code != http.StatusOK {
		t.Errorf("new password rejected: %d", w.Code)
	}

	if w, _ := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", reader.ID), env.admin, map[string]string{
		"email": "reader@test.dev", "role": "wizard", "is_active": "1",
	}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown role accepted: %d", w.Code)
	}

	var adminUser auth.User
	if err := env.db.Where("email = ?", "admin@test.dev").First(&adminUser).Error; err != nil {
		t.Fatal(err)
	}
	selfBody := map[string]string{
		"email": adminUser.Email, "role": rbac.RoleEditor, "is_active": "1",
	}
	// An empty string is an unchecked checkbox.
	selfBody["is_active"] = ""
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", adminUser.ID), env.admin, selfBody)
	if w.Code != http.StatusBadRequest {
		t.Errorf("self-deactivate allowed: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", adminUser.ID), env.admin, map[string]string{
		"email": adminUser.Email, "role": rbac.RoleEditor, "is_active": "1", "is_superuser": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Errorf("self-demote allowed: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/users/%d", adminUser.ID), env.admin, nil); w.Code != http.StatusBadRequest {
		t.Errorf("self-delete allowed: %d", w.Code)
	}

	// The last superuser can be neither demoted nor deleted.
	if err := env.db.Model(&auth.User{}).Where("email = ?", "editor@test.dev").Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", adminUser.ID), env.admin, map[string]string{
		"email": adminUser.Email, "first_name": "Admin", "last_name": "User",
		"role": rbac.RoleEditor, "is_active": "1", "is_superuser": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Errorf("last superuser demoted: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/users/%d", adminUser.ID), env.admin, nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("last superuser deleted: %d %v", w.Code, out)
	}

	readerTok, err := env.sessions.Create(reader.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", readerTok, nil); w.Code != http.StatusOK {
		t.Fatalf("reader session unusable before delete: %d", w.Code)
	}
	if w, out := doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/users/%d", reader.ID), env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete user: %d %v", w.Code, out)
	}
	if err := env.db.Where("email = ?", "reader@test.dev").First(&auth.User{}).Error; err == nil {
		t.Error("user row still present after delete")
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", readerTok, nil); w.Code == http.StatusOK {
		t.Error("deleted user's session still works")
	}
}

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

func TestPageSlugChangeRewritesPaths(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}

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

	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+parentID, env.admin,
		map[string]string{"title": "Hello", "slug": "renamed", "body": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %v", w.Code, out)
	}

	var got page.BasePage
	if err := env.db.Where("id = ?", parentID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Path != "root.renamed" {
		t.Errorf("parent path = %q, want root.renamed", got.Path)
	}
	var child page.BasePage
	if err := env.db.Where("slug = ?", "kid").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if child.Path != "root.renamed.kid" {
		t.Errorf("child path = %q, want root.renamed.kid", child.Path)
	}
}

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
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}

	sessions := auth.NewStore(db, testutil.SecretKey, 0)
	enforcer := rbac.NewEnforcer()
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	srv := admin.NewServer(db, sessions, enforcer, pages, ms, "Test Site", nil, nil)
	srv.SetSetupToken("tok-123")
	e := srv.Handler()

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

	w = post(`{"token":"tok-123"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing fields: %d (want 400)", w.Code)
	}

	if _, err := createAccount(db, "taken@test.dev", "pw-taken", "", "", ""); err != nil {
		t.Fatal(err)
	}
	w = post(`{"token":"tok-123","email":"taken@test.dev","password":"pw-admin"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Email is already taken") {
		t.Fatalf("setup with the email of an ordinary account: %d %s", w.Code, w.Body.String())
	}

	w = post(`{"token":"tok-123","email":"admin@test.dev","password":"pw-admin","first_name":"Admin","last_name":"User"}`)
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
