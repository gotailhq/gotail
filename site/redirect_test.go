package site_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/internal/testutil"
	"github.com/gotailhq/gotail/site"
)

// newServingEnv builds a site with one published page at /hello, and returns
// the router, the redirect store, the database, the site and that page.
func newServingEnv(t *testing.T, withRedirects bool) (*http.ServeMux, *redirect.Store, *gorm.DB, page.Site, *page.BasePage) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&testPage{})

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{}, &redirect.Redirect{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := redirect.Migrate(db); err != nil {
		t.Fatal(err)
	}

	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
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
	h := site.New(db, pages, ms, t.TempDir(), "https://example.com")
	if withRedirects {
		h = h.WithRedirects(store)
	}
	mux := http.NewServeMux()
	h.Register(mux)
	return mux, store, db, *defaultSite, hello.GetBasePage()
}

// TestRedirectServing covers what a visitor gets for a path that is no longer a
// page: the redirect's own status and location, and the 404 when the redirect
// cannot deliver what it promises.
func TestRedirectServing(t *testing.T) {
	mux, store, db, site, hello := newServingEnv(t, true)
	ctx := context.Background()

	// A permanent redirect to a page answers 301 and that page's URL.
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

	// A temporary one answers 302, and a URL destination passes through exactly
	// as it was written.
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

	// A live page wins. The store refuses this row (a live page already serves
	// the path), so it is written the way a hand-made row would arrive — which
	// is the case worth pinning: the page is served regardless.
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/hello", URL: "/elsewhere"}).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/hello", nil))
	if w.Code != http.StatusOK {
		t.Errorf("GET /hello = %d, want the page to win over a redirect", w.Code)
	}

	// A redirect to a page the site is not serving is refused at save time, so
	// the API cannot produce one...
	pages := page.NewStore(db)
	draft := &testPage{}
	draft.BasePage.Title, draft.BasePage.Slug = "Draft", "draft"
	if err := pages.CreatePage(ctx, hello, draft); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draft.BasePage.ID}); err == nil {
		t.Error("a redirect to a draft was stored")
	}
	// ...and one that exists anyway — written by hand, or left by an earlier
	// version — serves nobody rather than sending a visitor into a draft.
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draft.BasePage.ID}).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/soon", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /soon = %d, want 404 for a redirect to a draft", w.Code)
	}

	// A path with no redirect at all is still a 404.
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/never-existed", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /never-existed = %d, want 404", w.Code)
	}
}

// TestRedirectsOffServesNothing covers the flag: a handler built without a
// redirect store does not consult one, so an old path stays a 404 whatever the
// table happens to hold.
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
