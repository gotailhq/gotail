package gotails

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotailhq/gotails/core/page"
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
	app.SetupAdmin()
	app.SetupSite()
	app.SetupNoRoute() // what App.Run wires before serving

	engine := app.Engine()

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
