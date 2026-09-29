package site_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
	"github.com/gotailhq/gotail/site"
)

// errorEnv is a site handler serving a published homepage on a named site, so an
// error page has a real site to describe.
type errorEnv struct {
	handler *site.Handler
	mux     *http.ServeMux
	pages   *page.Store
	db      *gorm.DB
	logs    *bytes.Buffer
	dir     string // the working directory the templates are read from
}

func newErrorEnv(t *testing.T) *errorEnv {
	t.Helper()
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	ctx := context.Background()
	root, err := pages.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home := &testPage{}
	home.BasePage.Title = "Home"
	home.BasePage.Slug = "home"
	if err := pages.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.EnsureDefaultSite(ctx, "example.com", home.ID); err != nil {
		t.Fatal(err)
	}
	// A name, so the error page can prove it was given the site it is describing.
	defaultSite, err := pages.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defaultSite.SiteName = "Example"
	if err := pages.UpdateSite(ctx, *defaultSite); err != nil {
		t.Fatal(err)
	}
	// Templates are read relative to the working directory, so the test runs in
	// a directory of its own (the same way the framework resolves page
	// templates).
	dir := t.TempDir()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWd) })

	logs := &bytes.Buffer{}
	handler := site.New(db, pages, ms, t.TempDir(), "https://example.com").
		WithLogger(slog.New(slog.NewTextHandler(logs, nil)))
	mux := http.NewServeMux()
	handler.Register(mux)
	return &errorEnv{handler: handler, mux: mux, pages: pages, db: db, logs: logs, dir: dir}
}

// write puts a template file in the working directory (creating directories).
func (e *errorEnv) write(t *testing.T, name, body string) string {
	t.Helper()
	full := filepath.Join(e.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

func (e *errorEnv) get(path, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if host != "" {
		r.Host = host
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

// TestNotFoundErrorPage covers the 404 page: the conventional file is picked up
// without configuration, and it is executed with the status, the path that was
// asked for and the site name.
func TestNotFoundErrorPage(t *testing.T) {
	env := newErrorEnv(t)
	env.write(t, "templates/404.html", `<!doctype html>
<title>{{.Title}}</title>
<p>Nothing at {{.Path}} on {{.SiteName}}.</p>`)

	w := env.get("/nope/deeper", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"<title>404 Not Found</title>",
		"Nothing at /nope/deeper on Example.", // the path and the site name
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body is missing %q:\n%s", want, body)
		}
	}

	// A host that resolves to no site still renders: the data is thinner, which
	// is what the template's guards are for.
	w = env.get("/nope", "elsewhere.example")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "404 Not Found") {
		t.Errorf("unknown host: status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestErrorPageDefaults: a project that writes no error page still gets a real
// one — the page goTail ships — rather than a bare line.
func TestErrorPageDefaults(t *testing.T) {
	env := newErrorEnv(t)

	w := env.get("/nope", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"<title>404 Not Found — Example</title>", // the status and the site's name
		"This page could not be found",
		"/nope", // what was asked for
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the shipped 404 page is missing %q:\n%s", want, body)
		}
	}

	// A missing static file is the same page: the site's 404, not a bare line.
	w = env.get("/static/missing.css", "")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "This page could not be found") {
		t.Errorf("static 404 = %d %q", w.Code, w.Body.String())
	}

	// And the shipped 500 page, reached through a real failure.
	if err := env.db.Migrator().DropTable(&page.Site{}); err != nil {
		t.Fatal(err)
	}
	w = env.get("/sitemap.xml", "")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Something went wrong") {
		t.Errorf("shipped 500 = %d %q", w.Code, w.Body.String())
	}
}

// TestErrorPageRenderingFailure: a project's template that breaks under a status
// it cannot correct degrades to the shipped page, logged, rather than to a
// half-written response.
func TestErrorPageRenderingFailure(t *testing.T) {
	env := newErrorEnv(t)
	env.write(t, "templates/404.html", "<p>before</p>{{.NoSuchField}}")

	w := env.get("/nope", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "This page could not be found") || strings.Contains(body, "before") {
		t.Errorf("a broken project template answered %q, want the shipped page", body)
	}
	if !strings.Contains(env.logs.String(), "falling back to the built-in error page") {
		t.Errorf("the failure was not logged: %s", env.logs.String())
	}
}

// TestServerErrorPage: the 500 page is routed the same way, with the cause
// reported in the log — the one thing the visitor cannot be told.
func TestServerErrorPage(t *testing.T) {
	env := newErrorEnv(t)
	env.write(t, "templates/500.html", `<title>{{.Title}}</title><p>{{.SiteName}} is having a moment.</p>`)

	// A site table that is not there is a server error on the sitemap route: a
	// real failure, not a page that does not exist.
	if err := env.db.Migrator().DropTable(&page.Site{}); err != nil {
		t.Fatal(err)
	}

	w := env.get("/sitemap.xml", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %q)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "500 Internal Server Error") {
		t.Errorf("500 body = %q", w.Body.String())
	}
	if !strings.Contains(env.logs.String(), "server error") {
		t.Errorf("the cause was not logged: %s", env.logs.String())
	}

	// With the project's 500 page gone, the shipped one answers — still a 500,
	// still a page.
	if err := os.Remove(filepath.Join(env.dir, "templates", "500.html")); err != nil {
		t.Fatal(err)
	}
	w = env.get("/sitemap.xml", "")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Something went wrong") {
		t.Errorf("shipped 500 = %d %q", w.Code, w.Body.String())
	}
}
