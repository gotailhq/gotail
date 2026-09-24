package gotail

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

type webTestPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p webTestPage) ContentType() string          { return "webtest.WebTestPage" }
func (p webTestPage) AllowedParentTypes() []string { return nil }
func (p webTestPage) AllowedChildTypes() []string  { return nil }
func (p *webTestPage) GetBasePage() *page.BasePage { return &p.BasePage }

// TemplatePath points at a template file created by TestSPAServingAndSiteFallback.
func (p webTestPage) TemplatePath() string { return "home.html" }

// apiOnlyPage is the same page with no template: it is content the admin edits
// and the project's own code reads, and no URL renders it.
type apiOnlyPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p apiOnlyPage) ContentType() string          { return "webtest.APIOnlyPage" }
func (p apiOnlyPage) AllowedParentTypes() []string { return nil }
func (p apiOnlyPage) AllowedChildTypes() []string  { return nil }
func (p *apiOnlyPage) GetBasePage() *page.BasePage { return &p.BasePage }

// TemplatePath is empty: this type renders nothing, so a project that
// registers only types like this one is API-only.
func (p apiOnlyPage) TemplatePath() string { return "" }

// TestSPAServingAndSiteFallback verifies the single-binary serving model:
// /admin/* serves the embedded React SPA (index.html fallback for client
// routes, real assets for hashed files), and every other unmatched path
// falls through to public page serving.
func TestSPAServingAndSiteFallback(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{})

	// Public pages render from a template file relative to the working dir.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "home.html"), []byte("<html><body>HOME-PAGE {{.Body}}</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	app, err := New(Config{DatabaseURL: ":memory:", SiteName: "Web Test", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	engine := app.Handler()

	doGet := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	// SPA shell: /admin and client-side routes all fall back to index.html.
	for _, p := range []string{"/admin", "/admin/", "/admin/pages", "/admin/login"} {
		w := doGet(p)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA fallback %s: %d %q", p, w.Code, w.Body.String())
		}
	}

	// A hashed asset is served directly with its MIME type.
	entries, err := webFS.ReadDir("frontend/dist/assets")
	if err != nil {
		t.Fatalf("embedded dist missing: %v (run `npm run build` in frontend/)", err)
	}
	var jsName string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			jsName = e.Name()
			break
		}
	}
	if jsName == "" {
		t.Fatal("no JS asset in embedded dist")
	}
	w := doGet("/admin/assets/" + jsName)
	if w.Code != http.StatusOK {
		t.Fatalf("asset %s: %d", jsName, w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("asset content-type = %q", ct)
	}

	// Unknown asset under /admin falls back to index.html (client routing).
	w = doGet("/admin/assets/does-not-exist.js")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Fatalf("asset fallback: %d", w.Code)
	}

	// Public site: the homepage renders via the NoRoute delegation.
	w = doGet("/")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Fatalf("public page: %d %q", w.Code, w.Body.String())
	}
}

// TestAPIOnlyMode covers a project whose page types declare no template: no
// URL serves a page, so the framework mounts nothing that would claim one and
// the project's own routes answer instead. The admin, the stored files and the
// page tree are unaffected — a page still knows the URL it would have had.
func TestAPIOnlyMode(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&apiOnlyPage{})

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "style.css"), []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, err := New(Config{
		DatabaseURL: ":memory:",
		SiteName:    "Headless",
		StaticDir:   staticDir,
		MediaDir:    t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if !app.APIOnly() || app.HasPublicSite() {
		t.Fatalf("APIOnly() = %v, HasPublicSite() = %v with no template anywhere", app.APIOnly(), app.HasPublicSite())
	}

	// The project's own route owns the root path: nothing of the framework's
	// answers there, which is the whole point — no page catch-all, no sitemap.
	mux := app.Mux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	engine := app.Handler()
	doGet := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	if w := doGet("/api/health"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Errorf("the project's own route does not answer: %d %q", w.Code, w.Body.String())
	}
	for _, path := range []string{"/", "/sitemap.xml", "/robots.txt"} {
		if w := doGet(path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d in API-only mode, want 404 from the framework", path, w.Code)
		}
	}

	// The homepage still exists, under the default site, with the URL it would
	// have been served at — an API client that renders content itself needs it.
	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(context.Background())
	if err != nil {
		t.Fatalf("no default site in API-only mode: %v", err)
	}
	home, err := store.GetPage(context.Background(), site.RootPageID)
	if err != nil {
		t.Fatalf("the default site points at no page: %v", err)
	}
	if home.ContentType != "webtest.APIOnlyPage" {
		t.Errorf("homepage type = %q, want the registered API-only type", home.ContentType)
	}
	if got := home.GetURL(); got != "/" {
		t.Errorf("homepage GetURL() = %q, want /", got)
	}

	// The admin is still the admin, and stored files are still served.
	if w := doGet("/admin/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Errorf("the admin SPA is not served in API-only mode: %d", w.Code)
	}
	if w := doGet("/static/style.css"); w.Code != http.StatusOK || w.Body.String() != "body{color:red}" {
		t.Errorf("static files are not served in API-only mode: %d %q", w.Code, w.Body.String())
	}
}

// TestTemplatePathlessServedPageIs404 covers the mixed case: a project that
// serves pages from one type, and registers another type that renders nothing.
// The site is mounted, and the template-less page is a plain 404 rather than
// the 500 an empty template path used to produce.
func TestTemplatePathlessServedPageIs404(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{})
	page.RegisterPageType(&apiOnlyPage{})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "home.html"), []byte("<html><body>HOME-PAGE</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	app, err := New(Config{DatabaseURL: ":memory:", SiteName: "Mixed", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if !app.HasPublicSite() {
		t.Fatal("a templated type is registered, so the site must be mounted")
	}

	store := page.NewStore(app.DB())
	ctx := context.Background()
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}
	// The homepage was bootstrapped from the templated type, not from the
	// template-less one it was registered after.
	if home.ContentType != "webtest.WebTestPage" {
		t.Errorf("homepage type = %q, want the templated type", home.ContentType)
	}

	p := &apiOnlyPage{}
	p.Title, p.Slug = "Headless", "headless"
	if err := store.CreatePage(ctx, home, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/headless", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /headless = %d %q, want 404 (no template, not a server error)", w.Code, w.Body.String())
	}

	// A templated page under the same site still renders.
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Errorf("GET / = %d %q", w.Code, w.Body.String())
	}
}
