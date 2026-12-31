package site_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/internal/site"
	"gotail.org/internal/testutil"
)

// newServingEnv builds a site with one published page, at /hello.
func newServingEnv(t *testing.T, withRedirects bool) (*http.ServeMux, *redirect.Store, *gorm.DB, page.Site, *page.BasePage) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&testPage{})

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &redirect.Redirect{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := redirect.Migrate(db); err != nil {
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
	home := &testPage{}
	home.BasePage.Title, home.BasePage.Slug = "Home", "home"
	if err := pages.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.EnsureDefaultSite(ctx, "example.com", home.ID); err != nil {
		t.Fatal(err)
	}
	hello := &testPage{}
	hello.BasePage.Title, hello.BasePage.Slug, hello.Body = "Hello", "hello", "world"
	if err := pages.CreatePage(ctx, home.GetBasePage(), hello); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, hello); err != nil {
		t.Fatal(err)
	}
	defaultSite, err := pages.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}

	store := redirect.NewStore(db)
	h := site.New(site.Options{DB: db, Pages: pages, Media: ms, StaticDir: t.TempDir()})
	if withRedirects {
		h.Redirects = store
	}
	mux := http.NewServeMux()
	h.Register(mux)
	return mux, store, db, *defaultSite, hello.GetBasePage()
}

func TestRedirectServing(t *testing.T) {
	mux, store, db, site, hello := newServingEnv(t, true)
	ctx := context.Background()

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/hi", PageID: &hello.ID}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/hi", nil))
	if w.Code != http.StatusMovedPermanently {
		t.Errorf("GET /hi = %d, want 301", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/hello" {
		t.Errorf("GET /hi Location = %q, want /hello", loc)
	}

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/pricing", URL: "https://example.com/prices", Temporary: true}); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/pricing", nil))
	if w.Code != http.StatusFound {
		t.Errorf("GET /pricing = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "https://example.com/prices" {
		t.Errorf("GET /pricing Location = %q", loc)
	}

	for typed, visited := range map[string]string{
		"/caf%C3%A9":          "/caf%C3%A9",
		"/меню":               "/%D0%BC%D0%B5%D0%BD%D1%8E/",
		"/wiki/What_is_Go%3F": "/wiki/What_is_Go%3F?from=search",
		"/latin-1/caf%E9":     "/latin-1/caf%E9",
	} {
		if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: typed, PageID: &hello.ID}); err != nil {
			t.Fatal(err)
		}
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", visited, nil))
		if loc := w.Header().Get("Location"); loc != "/hello" {
			t.Errorf("GET %s = %d to %q, want the redirect that was entered as %s", visited, w.Code, loc, typed)
		}
	}

	// A live page wins. The store refuses such a redirect, so it is inserted directly.
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/hello", URL: "/elsewhere"}).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/hello", nil))
	if w.Code != http.StatusOK {
		t.Errorf("GET /hello = %d, want the page to win over a redirect", w.Code)
	}

	// The store refuses a redirect to a draft...
	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	draft := &testPage{}
	draft.BasePage.Title, draft.BasePage.Slug = "Draft", "draft"
	if err := pages.CreatePage(ctx, hello, draft); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draft.BasePage.ID}); err == nil {
		t.Error("a redirect to a draft was stored")
	}
	// ...and one that exists anyway is a 404.
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draft.BasePage.ID}).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/soon", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /soon = %d, want 404 for a redirect to a draft", w.Code)
	}

	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/never-existed", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /never-existed = %d, want 404", w.Code)
	}
}

func TestARedirectForAFileThatIsGone(t *testing.T) {
	mux, store, _, site, _ := newServingEnv(t, true)
	for old, to := range map[string]string{"/media/documents/menu-2025.pdf": "/media/documents/menu.pdf", "/static/old.css": "/static/style.css"} {
		if w := getFrom(mux, "example.com", old); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", old, w.Code)
		}
		if err := store.Create(t.Context(), &redirect.Redirect{SiteID: site.ID, OldPath: old, URL: to}); err != nil {
			t.Fatal(err)
		}
		if w := getFrom(mux, "example.com", old); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != to {
			t.Errorf("%s = %d to %q, want 301 to %s", old, w.Code, w.Header().Get("Location"), to)
		}
	}
}

func TestRedirectsOffServesNothing(t *testing.T) {
	mux, store, _, site, hello := newServingEnv(t, false)
	if err := store.Create(context.Background(), &redirect.Redirect{SiteID: site.ID, OldPath: "/hi", PageID: &hello.ID}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/hi", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /hi = %d with redirects off, want 404", w.Code)
	}
}

func TestAVisitorWhoLeavesIsNoServerError(t *testing.T) {
	_, _, db, _, _ := newServingEnv(t, true)
	var log bytes.Buffer
	h := site.New(site.Options{DB: db, Pages: page.NewStore(db), Media: media.NewStore(db, media.NewLocalBackend(t.TempDir())), StaticDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(&log, nil))})
	mux := http.NewServeMux()
	h.Register(mux)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	for _, path := range []string{"/hello", "/nothing", "/sitemap.xml"} {
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil).WithContext(ctx))
	}
	if log.Len() > 0 {
		t.Errorf("the log says:\n%s", &log)
	}
}
