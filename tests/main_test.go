package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// e2eTemplatePath is the template file that TestMain writes.
var e2eTemplatePath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gotail-e2e")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	e2eTemplatePath = filepath.Join(dir, "e2e.html")
	const html = `<html><title>{{.Title}}</title><p>{{.Body}}</p></html>`
	if err := os.WriteFile(e2eTemplatePath, []byte(html), 0o644); err != nil {
		log.Fatal(err)
	}
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	os.Exit(m.Run())
}

type e2ePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p e2ePage) ContentType() string { return "e2e.E2EPage" }

func (p e2ePage) AllowedParentTypes() []string { return nil }

func (p e2ePage) AllowedChildTypes() []string { return nil }

func (p e2ePage) TemplatePath() string { return e2eTemplatePath }

// mkPage creates and publishes a page, then reads it back so that it knows its URL.
func mkPage(t *testing.T, store *page.Store, parent *page.BasePage, title, slug string) *page.BasePage {
	t.Helper()
	p := &e2ePage{}
	p.Title, p.Slug = title, slug
	if err := store.CreatePage(context.Background(), parent, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetPage(context.Background(), p.GetBasePage().ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// captureDefaultLog points slog's default logger at buf and returns a func to undo that.
func captureDefaultLog(buf *bytes.Buffer) func() {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	return func() { slog.SetDefault(prev) }
}

// testEnv is an app with a signed-in admin.
type testEnv struct {
	app    *gotail.App
	cookie string
}

func newEnv(t *testing.T, more ...page.PageInterface) *testEnv {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	for _, p := range more {
		page.RegisterPageType(p)
	}

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SiteName: "Test", BaseURL: "https://main.test", SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Setup()

	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/admin/api/login",
		strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin"}`))
	req.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(login, req)
	if login.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", login.Code, login.Body.String())
	}
	cookie := ""
	for _, c := range login.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c.Value
		}
	}
	if cookie == "" {
		t.Fatal("sign-in set no session cookie")
	}
	return &testEnv{app: app, cookie: cookie}
}

// do runs one admin API request and decodes the JSON answer.
func (e *testEnv) do(t *testing.T, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	reader := strings.NewReader(body)
	req := httptest.NewRequest(method, path, reader)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: e.cookie})
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.app.Handler().ServeHTTP(w, req)
	out := map[string]any{}
	if b := w.Body.Bytes(); len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return w, out
}

// search runs the admin's search endpoint and returns the result titles.
func (e *testEnv) search(t *testing.T, q string) []string {
	t.Helper()
	w, out := e.do(t, "GET", "/admin/api/search?q="+q, "")
	if w.Code != http.StatusOK {
		t.Fatalf("search %q: %d %s", q, w.Code, w.Body.String())
	}
	rows, _ := out["results"].([]any)
	titles := make([]string, 0, len(rows))
	for _, r := range rows {
		row, _ := r.(map[string]any)
		titles = append(titles, strings.TrimSpace(toString(row["title"])))
	}
	return titles
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

func (e *testEnv) has(t *testing.T, q, title string) bool {
	t.Helper()
	for _, got := range e.search(t, q) {
		if got == title {
			return true
		}
	}
	return false
}

// signIn returns the session cookie for an account.
func signIn(t *testing.T, app *gotail.App, email, password string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/login", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	t.Fatalf("no session cookie in %v", w.Result().Cookies())
	return ""
}

func visit(app *gotail.App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func (e *testEnv) must(t *testing.T, method, path, body string) map[string]any {
	t.Helper()
	w, out := e.do(t, method, "/admin/api/"+path, body)
	if w.Code >= 400 {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return out
}

func start(t *testing.T, db *gorm.DB, types ...page.PageInterface) *gotail.App {
	t.Helper()
	page.ResetPageTypes()
	hooks.Reset() // an app of an earlier test would index the pages too
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range types {
		app.RegisterPageType(p)
	}
	app.Setup()
	return app
}

// adminExtrasApp builds a started app whose admin shell can be served.
func adminExtrasApp(t *testing.T, cfg gotail.Config) *gotail.App {
	t.Helper()
	cfg.DB = testutil.NewMemoryDB(t)
	cfg.SecretKey = testutil.SecretKey
	cfg.MediaDir = t.TempDir()
	if cfg.SiteName == "" {
		cfg.SiteName = "Extras"
	}
	app, err := gotail.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()
	return app
}

func serveAdmin(app *gotail.App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}
