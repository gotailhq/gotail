package site_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/site"
	"gotail.org/internal/testutil"
)

// testTemplatePath is the template file that TestMain writes.
var testTemplatePath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "site-test")
	if err != nil {
		log.Fatal(err)
	}
	testTemplatePath = filepath.Join(dir, "test.html")
	const html = `<html><title>{{.Title}}</title><p>{{.Body}}</p></html>`
	if err := os.WriteFile(testTemplatePath, []byte(html), 0o644); err != nil {
		log.Fatal(err)
	}
	page.ResetPageTypes()
	page.RegisterPageType(&testPage{})
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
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

type testPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p testPage) ContentType() string          { return "test.TestPage" }
func (p testPage) AllowedParentTypes() []string { return nil }
func (p testPage) AllowedChildTypes() []string  { return nil }

func (p testPage) TemplatePath() string { return testTemplatePath }

func TestServePageSeeded(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}

	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	storage := media.NewLocalBackend(t.TempDir())
	ms := media.NewStore(db, storage)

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
	p := &testPage{}
	p.BasePage.Title = "Hello"
	p.BasePage.Slug = "hello"
	p.Body = "world"
	if err := pages.CreatePage(ctx, home.GetBasePage(), p); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	r := http.NewServeMux()
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: t.TempDir()})
	h.Register(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "<title>Hello</title>") || !strings.Contains(body, "world") {
		t.Errorf("page body = %s", body)
	}

	wRoot := httptest.NewRecorder()
	r.ServeHTTP(wRoot, httptest.NewRequest("GET", "/", nil))
	if wRoot.Code != http.StatusOK || !strings.Contains(wRoot.Body.String(), "<title>Home</title>") {
		t.Errorf("root serve: status=%d body=%s", wRoot.Code, wRoot.Body.String())
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest("GET", "/nope", nil))
	if w2.Code != http.StatusNotFound {
		t.Errorf("missing page status = %d", w2.Code)
	}
}

func TestServePageNoSite(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	ctx := context.Background()
	root, err := pages.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := &testPage{}
	p.BasePage.Title = "Hello"
	p.BasePage.Slug = "hello"
	if err := pages.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	r := http.NewServeMux()
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: t.TempDir()})
	h.Register(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/hello", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("no-site status = %d, want 404", w.Code)
	}
}

func TestServeMedia(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	storage := media.NewLocalBackend(t.TempDir())
	ms := media.NewStore(db, storage)

	jpegData := makeJPEG(t, 8, 8)
	img := testutil.Stored(t, db, media.Image{Title: "pic", Upload: bytes.NewReader(jpegData)})

	r := http.NewServeMux()
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: t.TempDir()})
	h.Register(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/media/"+img.File, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), jpegData) {
		t.Errorf("served bytes differ from upload")
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("content-type = %q", ct)
	}
	// Uploads are untrusted: an SVG must neither run a script on this origin nor load anything.
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "default-src 'none';") || !strings.HasSuffix(csp, "; sandbox") {
		t.Errorf("an upload may do too much: Content-Security-Policy = %q", csp)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest("GET", "/media/missing.jpg", nil))
	if w2.Code != http.StatusNotFound {
		t.Errorf("missing media status = %d", w2.Code)
	}
}

func TestSitemapAndRobots(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	storage := media.NewLocalBackend(t.TempDir())
	ms := media.NewStore(db, storage)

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
	p := &testPage{}
	p.BasePage.Title = "Hello"
	p.BasePage.Slug = "hello"
	if err := pages.CreatePage(ctx, home.GetBasePage(), p); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	r := http.NewServeMux()
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: t.TempDir()})
	h.Register(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("sitemap status = %d", w.Code)
	}
	sm := w.Body.String()
	if !strings.Contains(sm, "https://example.com/hello") || !strings.Contains(sm, "<urlset") {
		t.Errorf("sitemap = %s", sm)
	}
	if !strings.Contains(sm, "https://example.com/") {
		t.Errorf("sitemap missing root entry: %s", sm)
	}
	if err := db.Exec("UPDATE gotail_pages SET updated_at = NULL").Error; err != nil {
		t.Fatal(err)
	}
	undated := httptest.NewRecorder()
	r.ServeHTTP(undated, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if body := undated.Body.String(); !strings.Contains(body, "/hello") || strings.Contains(body, "lastmod") {
		t.Errorf("pages without a date: %s", body)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest("GET", "/robots.txt", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("robots status = %d", w2.Code)
	}
	if !strings.Contains(w2.Body.String(), "Sitemap: https://example.com/sitemap.xml") {
		t.Errorf("robots = %s", w2.Body.String())
	}
}

func TestServeStatic(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "style.css"), []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file outside the static dir that a traversal attempt would reach.
	if err := os.WriteFile(filepath.Join(t.TempDir(), "..", "secret.txt"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := http.NewServeMux()
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: staticDir})
	h.Register(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/static/style.css", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("static status = %d body=%s", w.Code, w.Body.String())
	}
	if got := w.Body.String(); got != "body{color:red}" {
		t.Errorf("static body = %q", got)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/css") {
		t.Errorf("static content-type = %q", ct)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest("GET", "/static/missing.css", nil))
	if w2.Code != http.StatusNotFound {
		t.Fatalf("missing static status = %d", w2.Code)
	}

	// net/http cleans the path and redirects before the static handler sees it.
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest("GET", "/static/../secret.txt", nil))
	switch {
	case w3.Code == http.StatusNotFound:
	case w3.Code >= 300 && w3.Code < 400:
		loc := w3.Header().Get("Location")
		if loc == "" {
			t.Fatalf("traversal redirect without a Location: %d", w3.Code)
		}
		w4 := httptest.NewRecorder()
		r.ServeHTTP(w4, httptest.NewRequest("GET", loc, nil))
		if w4.Code != http.StatusNotFound {
			t.Fatalf("traversal followed to %s = %d (must be 404)", loc, w4.Code)
		}
	default:
		t.Fatalf("traversal status = %d (must be 404 or a redirect)", w3.Code)
	}
	if strings.Contains(w3.Body.String(), "nope") {
		t.Fatal("traversal served the file outside the static directory")
	}
}
