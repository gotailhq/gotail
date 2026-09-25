package gotail

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// TestPublicSiteErrorPages covers the wiring behind styled 404/500 pages: the
// conventional file in the project wins, the site handler renders it with the
// site it resolved, and a project that has written none gets the page goTail
// ships.
func TestPublicSiteErrorPages(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("templates/404.html", `<title>{{.Title}}</title><p>Nowhere: {{.Path}}</p>`)

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	newApp := func(cfg Config) (*App, http.Handler) {
		t.Helper()
		cfg.DatabaseURL = ":memory:"
		if cfg.MediaDir == "" {
			cfg.MediaDir = t.TempDir()
		}
		app, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app, app.Handler()
	}

	get := func(engine http.Handler, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	// The conventional file, with no configuration at all.
	_, engine := newApp(Config{SiteName: "Error Test"})
	w := get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	if body := w.Body.String(); !strings.Contains(body, "<title>404 Not Found</title>") || !strings.Contains(body, "Nowhere: /nowhere") {
		t.Errorf("404 body = %s", body)
	}

	// Nothing conventional anywhere: the page goTail ships, so a project without
	// error templates is not left with a bare line.
	empty := t.TempDir()
	if err := os.Chdir(empty); err != nil {
		t.Fatal(err)
	}
	_, engine = newApp(Config{})
	w = get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "This page could not be found") {
		t.Errorf("shipped 404 = %s", body)
	}
}
