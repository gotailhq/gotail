package redirect_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
)

// newEnv builds a database with a home page and one site.
func newEnv(t *testing.T) (*redirect.Store, *page.Store, page.Site, *page.BasePage) {
	t.Helper()
	// The registry is process-wide, so each test starts from its own types.
	page.ResetPageTypes()
	page.RegisterPageType(&redirPage{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}, &versioning.Revision{})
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
		"/about-us":                         "/about-us",
		"about-us":                          "/about-us",
		"/about-us/":                        "/about-us",
		"//about-us//team//":                "/about-us/team",
		"/about-us?utm_source=email":        "/about-us",
		"/about-us#contact":                 "/about-us",
		"https://example.com/about":         "/about",
		"":                                  "",
		"/":                                 "/",
		"   /spaced/  ":                     "/spaced",
		"/caf%C3%A9/men%C3%BC":              "/café/menü",
		"https://example.com/caf%C3%A9?x=1": "/café",
		"/what-is-go%3F":                    "/what-is-go?",
		"/50%-off":                          "/50%-off",
		"/%FF":                              "/%FF",
		"/nul%00":                           "/nul%00",
		"/to/https://example.com/x":         "/to/https:/example.com/x",
	}
	for in, want := range cases {
		if got := redirect.NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateURL(t *testing.T) {
	for _, ok := range []string{"https://example.com/x", "http://example.com", "//cdn.example.com/x", "/news", "/news/2026", "#"} {
		if err := redirect.ValidateURL(ok); err != nil {
			t.Errorf("ValidateURL(%q) = %v, want accepted", ok, err)
		}
	}
	for _, bad := range []string{"", "example.com", "about-us", "mailto:x@example.com", "javascript:alert(1)", "ftp://example.com"} {
		if err := redirect.ValidateURL(bad); err == nil {
			t.Errorf("ValidateURL(%q) was accepted, want refused", bad)
		}
	}
}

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

	clash := &redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", PageID: &id}
	if err := store.Create(ctx, clash); !errors.Is(err, redirect.ErrPathInUse) {
		t.Errorf("a live page's path = %v, want ErrPathInUse", err)
	}

	first := &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "/pricing"}
	if err := store.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := &redirect.Redirect{SiteID: site.ID, OldPath: "prices/", URL: "/other"}
	if err := store.Create(ctx, second); !errors.Is(err, redirect.ErrExists) {
		t.Errorf("the same path twice = %v, want ErrExists", err)
	}

	// A chain is followed when it is resolved, so it can be stored.
	chain := &redirect.Redirect{SiteID: site.ID, OldPath: "/old-prices", URL: "/prices"}
	if err := store.Create(ctx, chain); err != nil {
		t.Errorf("a URL destination naming a redirected path = %v, want accepted", err)
	}
}

func TestARedirectWouldNotWorkWhereGoTailAnswersItself(t *testing.T) {
	store, _, site, _ := newEnv(t)
	for path, refused := range map[string]bool{
		"/sitemap.xml": true, "robots.txt/": true, "/favicon.ico": true, "/admin": true, "/admin/pages": true,
		"/administration": false, "/blog/sitemap.xml": false, "/media/documents/menu.pdf": false, "/static/old.css": false,
	} {
		err := store.Create(t.Context(), &redirect.Redirect{SiteID: site.ID, OldPath: path, URL: "/new"})
		if refused != (err != nil && strings.Contains(err.Error(), "GoTail itself")) || !refused && err != nil {
			t.Errorf("a redirect for %s: %v", path, err)
		}
	}
}

func TestImportInOneTransactionSkipsTakenPaths(t *testing.T) {
	store, pages, site, _ := newEnv(t)
	ctx := context.Background()
	paths := []string{"/one", "/two", "/one/", "/three"}
	taken := 0
	err := pages.DB().Transaction(func(tx *gorm.DB) error {
		for _, path := range paths {
			err := redirect.NewStore(tx).Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: path, URL: "/new"})
			if errors.Is(err, redirect.ErrExists) {
				taken++
			} else if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || taken != 1 {
		t.Fatalf("the import = %v with %d taken paths, want 1", err, taken)
	}
	if stored, err := store.List(ctx, site.ID); err != nil || len(stored) != 3 {
		t.Errorf("stored %d redirects (%v), want 3", len(stored), err)
	}
}

func TestCreateRefusesSelfRedirect(t *testing.T) {
	store, pages, site, home := newEnv(t)
	ctx := context.Background()
	target := mkPage(t, pages, home, "about")
	targetID := uint(target.ID)

	self := &redirect.Redirect{SiteID: site.ID, OldPath: "/about", PageID: &targetID}
	err := store.Create(ctx, self)
	// Either refusal is right. The path is checked first.
	if !errors.Is(err, redirect.ErrPathInUse) && !errors.Is(err, redirect.ErrSelf) {
		t.Fatalf("a self-redirect = %v, want a refusal", err)
	}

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

// A browser remembers a permanent redirect for good, also when a temporary one on the way is long gone.
func TestAChainIsPermanentOnlyIfAllOfItIs(t *testing.T) {
	store, pages, site, home := newEnv(t)
	about := mkPage(t, pages, home, "about").ID
	for end, last := range map[string]redirect.Redirect{"page": {PageID: &about}, "address": {URL: "https://example.com/"}} {
		for _, temporary := range [][3]bool{{}, {true, false, false}, {false, true, false}, {false, false, true}, {true, true, true}} {
			path := fmt.Sprintf("/%s-%t-%t-%t", end, temporary[0], temporary[1], temporary[2])
			for i, r := range []redirect.Redirect{{OldPath: path, URL: path + "/2"}, {OldPath: path + "/2", URL: path + "/3"}, last} {
				if i == 2 {
					r.OldPath = path + "/3"
				}
				r.SiteID, r.Temporary = site.ID, temporary[i]
				if err := store.Create(t.Context(), &r); err != nil {
					t.Fatal(err)
				}
			}
			got, ok := store.Resolve(t.Context(), site.ID, path)
			if want := temporary != [3]bool{}; !ok || got.Temporary != want {
				t.Errorf("%s leads to %+v (%v), want temporary %v", path, got, ok, want)
			}
		}
	}
}

func TestAChainEndsAtAPageThatIsOnline(t *testing.T) {
	store, pages, site, home := newEnv(t)
	for _, r := range []redirect.Redirect{{OldPath: "/old-shop", URL: "/shop"}, {OldPath: "/shop", URL: "/store"}} {
		r.SiteID = site.ID
		if err := store.Create(t.Context(), &r); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"/store", "/shop"} {
		if got, ok := store.Resolve(t.Context(), site.ID, "/old-shop"); !ok || got.Target() != want {
			t.Errorf("/old-shop leads to %+v (%v), want %s", got, ok, want)
		}
		if want == "/store" {
			mkPage(t, pages, home, "shop")
		}
	}
}

func TestSitesWithTheSameFrontPageShareTheirRedirects(t *testing.T) {
	store, pages, main, home := newEnv(t)
	about := mkPage(t, pages, home, "about")
	www, other := page.Site{Hostname: "www.example.com", RootPageID: home.ID}, page.Site{Hostname: "about.example.com", RootPageID: about.ID}
	for _, site := range []*page.Site{&www, &other} {
		if err := pages.CreateSite(t.Context(), site); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []redirect.Redirect{
		{SiteID: main.ID, OldPath: "/about-us", PageID: &about.ID}, {SiteID: main.ID, OldPath: "/both", URL: "/of-main"}, {SiteID: www.ID, OldPath: "/both", URL: "/of-www"},
	} {
		if err := store.Create(t.Context(), &r); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		site       page.Site
		path, want string
	}{
		{main, "/about-us", "/about"}, {www, "/about-us", "/about"}, {other, "/about-us", ""},
		{main, "/both", "/of-main"}, {www, "/both", "/of-www"},
	} {
		if got, _ := store.Resolve(t.Context(), c.site.ID, c.path); got.Target() != c.want {
			t.Errorf("%s%s leads to %q, want %q", c.site.Hostname, c.path, got.Target(), c.want)
		}
	}
}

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

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/about-us-legacy", PageID: &targetID}); err != nil {
		t.Fatal(err)
	}
	res, ok := store.Resolve(ctx, site.ID, "/about-us-legacy")
	if !ok || res.PageID != targetID || res.Path != "/about" || res.Temporary {
		t.Fatalf("page redirect resolved to %+v (ok=%v), want /about", res, ok)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/about-us-legacy/?utm=x"); !ok {
		t.Error("a path with a query string did not resolve")
	}

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "https://example.com/pricing", Temporary: true}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/prices")
	if !ok || res.URL != "https://example.com/pricing" || !res.Temporary {
		t.Fatalf("URL redirect resolved to %+v (ok=%v)", res, ok)
	}

	// A chain ends at its last destination.
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/middle"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/middle", URL: "https://example.com/final"}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/old")
	if !ok || res.URL != "https://example.com/final" || res.Temporary {
		t.Fatalf("a chain resolved to %+v (ok=%v), want the end of the chain", res, ok)
	}

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/moved-page", PageID: &targetID, Temporary: true}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/moved-page")
	if !ok || res.PageID != targetID || res.Path != "/about" || !res.Temporary {
		t.Fatalf("a page destination resolved to %+v (ok=%v)", res, ok)
	}

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/start", PageID: &homeID}); err != nil {
		t.Fatal(err)
	}
	res, ok = store.Resolve(ctx, site.ID, "/start")
	if !ok || res.Path != "/" {
		t.Fatalf("a redirect to the site root resolved to %+v (ok=%v), want /", res, ok)
	}

	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/loop-a", URL: "/loop-b"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &redirect.Redirect{SiteID: site.ID, OldPath: "/loop-b", URL: "/loop-a"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/loop-a"); ok {
		t.Error("a loop resolved to something")
	}

	// Create refuses a draft as destination, so the row is written directly.
	if err := pages.DB().Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/soon", PageID: &draftID}).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Resolve(ctx, site.ID, "/soon"); ok {
		t.Error("a redirect to an unpublished page resolved")
	}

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

	if _, ok := store.Resolve(ctx, site.ID, "/never-existed"); ok {
		t.Error("a path with no redirect resolved")
	}
	if _, ok := store.Resolve(ctx, 0, "/about-us"); ok {
		t.Error("a redirect resolved with no site")
	}
}

func TestUpdateKeepsThePath(t *testing.T) {
	store, _, site, home := newEnv(t)
	ctx := context.Background()
	pageID := uint(home.ID)

	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/new"}
	if err := store.Create(ctx, rd); err != nil {
		t.Fatal(err)
	}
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

// gormQuiet fails a test when gorm logs a missing row.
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

func TestResolveMissIsQuiet(t *testing.T) {
	quiet := &gormQuiet{Interface: logger.Default, t: t}
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}).Session(&gorm.Session{Logger: quiet})
	s := redirect.NewStore(db)
	if got, ok := s.Resolve(context.Background(), 1, "/nothing-serves-this"); ok {
		t.Errorf("a path with no redirect resolved to %+v", got)
	}
}

func TestUpdateChecksTheDestination(t *testing.T) {
	store, pages, site, home := newEnv(t)
	ctx := context.Background()
	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "/pricing"}
	if err := store.Create(ctx, rd); err != nil {
		t.Fatal(err)
	}
	draft := &redirPage{}
	draft.Title, draft.Slug = "Draft", "draft"
	if err := pages.CreatePage(ctx, home, draft); err != nil {
		t.Fatal(err)
	}
	served := mkPage(t, pages, home, "prices")
	for name, id := range map[string]uint{"a draft": draft.ID, "the page at the old path": served.ID, "a page that is gone": 9999} {
		if err := store.Update(ctx, &redirect.Redirect{ID: rd.ID, PageID: &id}); err == nil {
			t.Errorf("the redirect was sent to %s", name)
		}
	}
}
