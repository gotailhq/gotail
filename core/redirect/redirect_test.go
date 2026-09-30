package redirect_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/internal/testutil"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newEnv builds a database with a page tree and one site, which is what a
// redirect needs to exist at all: a path is a path on a site, and a page
// destination has to resolve to a public URL.
func newEnv(t *testing.T) (*redirect.Store, *page.Store, page.Site, *page.BasePage) {
	t.Helper()
	// The registry is process-wide, so each test starts from its own types.
	page.ResetPageTypes()
	page.RegisterPageType(&redirPage{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := redirect.Migrate(db); err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	ctx := context.Background()
	root, err := pages.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home := &redirPage{}
	home.Title, home.Slug = "Home", "home"
	if err := pages.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.EnsureDefaultSite(ctx, "example.com", home.ID); err != nil {
		t.Fatal(err)
	}
	site, err := pages.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return redirect.NewStore(db), pages, *site, home.GetBasePage()
}

type redirPage struct {
	page.BasePage `gorm:"embedded"`
}

// uintPtr is the address of a page id, which is how a redirect holds one.
func uintPtr(v uint) *uint { return &v }

func (p redirPage) ContentType() string          { return "redir.Page" }
func (p redirPage) AllowedParentTypes() []string { return nil }
func (p redirPage) AllowedChildTypes() []string  { return nil }
func (p redirPage) TemplatePath() string         { return "" }

// mkPage creates and publishes a page named for its slug, and returns it.
func mkPage(t *testing.T, pages *page.Store, parent *page.BasePage, slug string) *page.BasePage {
	t.Helper()
	p := &redirPage{}
	p.Title, p.Slug = slug, slug
	if err := pages.CreatePage(context.Background(), parent, p); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p.GetBasePage()
}

func TestNormalizePath(t *testing.T) {
	cases := map[string]string{
		"/about-us":                  "/about-us",
		"about-us":                   "/about-us",
		"/about-us/":                 "/about-us",
		"//about-us//team//":         "/about-us/team",
		"/about-us?utm_source=email": "/about-us",
		"/about-us#contact":          "/about-us",
		"https://example.com/about":  "/about",
		"":                           "",
		"/":                          "/",
		"   /spaced/  ":              "/spaced",
	}
	for in, want := range cases {
		if got := redirect.NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateURL(t *testing.T) {
	// Accepted: an absolute URL, a protocol-relative address, a site path, and
	// a bare hash (which keeps a visitor where they are).
	for _, ok := range []string{"https://example.com/x", "http://example.com", "//cdn.example.com/x", "/news", "/news/2026", "#"} {
		if err := redirect.ValidateURL(ok); err != nil {
			t.Errorf("ValidateURL(%q) = %v, want accepted", ok, err)
		}
	}
	// Refused: anything a Location header could not mean.
	for _, bad := range []string{"", "example.com", "about-us", "mailto:x@example.com", "javascript:alert(1)", "ftp://example.com"} {
		if err := redirect.ValidateURL(bad); err == nil {
			t.Errorf("ValidateURL(%q) was accepted, want refused", bad)
		}
	}
}

// TestCreateValidates covers what must not be stored: two destinations, no
// destination, the site root, and a path a live page already serves.
func TestCreateValidates(t *testing.T) {
	store, pages, site, home := newEnv(t)
	ctx := context.Background()
	live := mkPage(t, pages, home, "about-us")

	id := uint(live.ID)
	both := &redirect.Redirect{SiteID: site.ID, OldPath: "/x", PageID: &id, URL: "/y"}
	if err := store.Create(ctx, both); !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("two destinations = %v, want ErrInvalid", err)
	}
	none := &redirect.Redirect{SiteID: site.ID, OldPath: "/x"}
	if err := store.Create(ctx, none); !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("no destination = %v, want ErrInvalid", err)
	}
	root := &redirect.Redirect{SiteID: site.ID, OldPath: "/", PageID: &id}
	if err := store.Create(ctx, root); !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("the site root = %v, want ErrInvalid", err)
	}
	bad := &redirect.Redirect{SiteID: site.ID, OldPath: "/x", URL: "not a url"}
	if err := store.Create(ctx, bad); !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("a junk URL = %v, want ErrInvalid", err)
	}

	// A live page already answers for its own path, so a redirect there would
	// never be reached: refused rather than stored and ignored.
	clash := &redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", PageID: &id}
	if err := store.Create(ctx, clash); !errors.Is(err, redirect.ErrPathInUse) {
		t.Errorf("a live page's path = %v, want ErrPathInUse", err)
	}

	// The same path twice on one site is a conflict, not two rows.
	first := &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "/pricing"}
	if err := store.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := &redirect.Redirect{SiteID: site.ID, OldPath: "prices/", URL: "/other"}
	if err := store.Create(ctx, second); !errors.Is(err, redirect.ErrExists) {
		t.Errorf("the same path twice = %v, want ErrExists", err)
	}

	// A URL destination may point at a path that has its own redirect: the
	// chain is followed at resolve time, so it is stored as written.
	chain := &redirect.Redirect{SiteID: site.ID, OldPath: "/old-prices", URL: "/prices"}
	if err := store.Create(ctx, chain); err != nil {
		t.Errorf("a URL destination naming a redirected path = %v, want accepted", err)
	}
}

// TestCreateRefusesSelfRedirect covers the one destination that is never a
// redirect: a page sent to the URL it is already served at. Nothing creates it
// on purpose — it is the page an editor is looking at, picked by mistake — and
// it could never serve, because the page is found first.
func TestCreateRefusesSelfRedirect(t *testing.T) {
	store, pages, site, home := newEnv(t)
	ctx := context.Background()
	target := mkPage(t, pages, home, "about")
	targetID := uint(target.ID)

	self := &redirect.Redirect{SiteID: site.ID, OldPath: "/about", PageID: &targetID}
	err := store.Create(ctx, self)
	// "/about" is the page's own path, so it is refused twice over: no live
	// page's path may be a redirect's source, and a page may not be sent to
	// itself. Either refusal is the right answer; the path rule is checked
	// first, so that is the one that comes back.
	if !errors.Is(err, redirect.ErrPathInUse) && !errors.Is(err, redirect.ErrSelf) {
		t.Fatalf("a self-redirect = %v, want a refusal", err)
	}

	// The same rule reached through the update path, which is how a redirect
	// that answers for another path gets pointed at a page it must not: the
	// destination is checked against the stored path.
	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/about-legacy", URL: "https://example.com"}
	if err := store.Create(ctx, rd); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(ctx, &redirect.Redirect{ID: rd.ID, PageID: &targetID}); err != nil {
		t.Errorf("moving a redirect to another page = %v, want accepted", err)
	}
	stored, err := store.Get(ctx, rd.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.PageID == nil || *stored.PageID != targetID || stored.URL != "" {
		t.Errorf("after the update the redirect is %+v", stored)
	}
}

// TestResolve covers what a request to an old path actually gets: a page, an
// address, a chain, and the cases that must degrade to a 404 rather than send a
// visitor somewhere wrong.
func TestResolve(t *testing.T) {
	store, pages, site, home := newEnv(t)
	ctx := context.Background()
	target := mkPage(t, pages, home, "about")
	draft := &redirPage{}
	draft.Title, draft.Slug = "draft-page", "draft"
	if err := pages.CreatePage(ctx, home, draft); err != nil {
		t.Fatal(err)
	}

	targetID := uint(target.ID)
	draftID := uint(draft.ID)
	homeID := uint(home.ID)

	// A page destination resolves to that page's public URL. The old path is a
	// different one, because the page's own path is refused as a redirect (see
	// TestCreateValidates).
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/about-us-legacy", PageID: &targetID}); err != nil {
		t.Fatal(err)
	}
	res, ok := store.Resolve(ctx, site.ID, "/about-us-legacy")
	if !ok || res.PageID != targetID || res.Path != "/about" || res.Temporary {
		t.Fatalf("page redirect resolved to %+v (ok=%v), want /about", res, ok)
	}
	// The path is normalized on the way in, so the untidy request still finds it.
	if _, ok := store.Resolve(ctx, site.ID, "/about-us-legacy/?utm=x"); !ok {
		t.Error("a path with a query string did not resolve")
	}

	// A URL destination is final: nothing follows it.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "https://example.com/pricing", Temporary: true}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/prices")
	if !ok || res.URL != "https://example.com/pricing" || !res.Temporary {
		t.Fatalf("URL redirect resolved to %+v (ok=%v)", res, ok)
	}

	// A chain ends at the last URL destination: a path moved twice, with the
	// middle hop left in place. The permanence that wins is the last one's,
	// because that is the answer a client caches.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/middle", Temporary: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/middle", URL: "https://example.com/final"}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/old")
	if !ok || res.URL != "https://example.com/final" || res.Temporary {
		t.Fatalf("a chain resolved to %+v (ok=%v), want the end of the chain", res, ok)
	}

	// A page destination is where it stops: the page owns its URL, so a
	// redirect to a page is a redirect to the page.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/moved-page", PageID: &targetID, Temporary: true}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/moved-page")
	if !ok || res.PageID != targetID || res.Path != "/about" || !res.Temporary {
		t.Fatalf("a page destination resolved to %+v (ok=%v)", res, ok)
	}

	// The site's own root page redirects to "/" rather than to nothing.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/start", PageID: &homeID}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/start")
	if !ok || res.Path != "/" {
		t.Fatalf("a redirect to the site root resolved to %+v (ok=%v), want /", res, ok)
	}

	// A loop resolves to nothing, rather than following itself forever.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/loop-a", URL: "/loop-b"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/loop-b", URL: "/loop-a"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/loop-a"); ok {
		t.Error("a loop resolved to something")
	}

	// A destination that is gone or unpublished is refused at save time now:
	// the API will not store a redirect that promises a visitor something the
	// site is not serving. Resolution still has to survive such a row — one
	// written before the check existed, or by hand — so it is written directly
	// and asked about below.
	if err := pages.DB().Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draftID}).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/soon"); ok {
		t.Error("a redirect to an unpublished page resolved")
	}

	// A deleted destination degrades the same way. The page is created first,
	// because a redirect to a page that never existed is refused instead.
	vanishes := mkPage(t, pages, home, "vanishes")
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/vanished", PageID: uintPtr(uint(vanishes.ID))}); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/vanished"); !ok {
		t.Fatal("a redirect to a published page did not resolve")
	}
	if err := pages.DeletePage(ctx, vanishes, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/vanished"); ok {
		t.Error("a redirect to a deleted page resolved")
	}

	// A path with no redirect, and a site with none, resolve to nothing.
	if _, ok := store.Resolve(ctx, site.ID, "/never-existed"); ok {
		t.Error("a path with no redirect resolved")
	}
	if _, ok := store.Resolve(ctx, 0, "/about-us"); ok {
		t.Error("a redirect resolved with no site")
	}
}

// TestUpdateKeepsThePath covers the rule that makes the table legible: an edit
// changes where a redirect goes, never what it answers for.
func TestUpdateKeepsThePath(t *testing.T) {
	store, _, site, home := newEnv(t)
	ctx := context.Background()
	pageID := uint(home.ID)

	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/new"}
	if err := store.Create(ctx, rd); err != nil {
		t.Fatal(err)
	}
	// A caller that tries to move the path and the site is ignored on both: the
	// stored row keeps answering for the path it was created with.
	moved := &redirect.Redirect{ID: rd.ID, OldPath: "/somewhere-else", SiteID: 99, PageID: &pageID}
	if err := store.Update(ctx, moved); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, rd.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OldPath != "/old" || got.SiteID != site.ID {
		t.Errorf("update moved the redirect to %q on site %d", got.OldPath, got.SiteID)
	}
	if got.PageID == nil || *got.PageID != pageID || got.URL != "" {
		t.Errorf("update did not change the destination: %+v", got)
	}
}

// TestDeleteByPage covers the cleanup a page deletion needs: a redirect whose
// destination is gone promises something it cannot deliver.
func TestDeleteByPage(t *testing.T) {
	store, _, site, home := newEnv(t)
	ctx := context.Background()
	pageID := uint(home.ID)

	for _, path := range []string{"/one", "/two"} {
		if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: path, PageID: &pageID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/elsewhere", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	n, err := store.CountByPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("CountByPage = %d, want 2", n)
	}
	removed, err := store.DeleteByPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Errorf("DeleteByPage removed %d, want 2", removed)
	}
	left, err := store.List(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].OldPath != "/elsewhere" {
		t.Errorf("after cleanup: %+v", left)
	}
}

// gormQuiet fails a test when gorm reports a query error, which keeps the rule "a
// lookup that finds nothing is an answer, not an error" honest: First logs every
// miss, Find logs none.
type gormQuiet struct {
	logger.Interface
	t *testing.T
}

func (l gormQuiet) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if err == nil {
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		l.t.Errorf("gorm logged a missing row: %v", err)
		return
	}
	l.t.Logf("gorm reported: %v", err)
}

// TestResolveMissIsQuiet: a path with no redirect is the usual answer — every 404
// walks this — and it must not write to the query log.
func TestResolveMissIsQuiet(t *testing.T) {
	quiet := &gormQuiet{Interface: logger.Default, t: t}
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}).Session(&gorm.Session{Logger: quiet})
	s := redirect.NewStore(db)
	if got, ok := s.Resolve(context.Background(), 1, "/nothing-serves-this"); ok {
		t.Errorf("a path with no redirect resolved to %+v", got)
	}
}
