package redirect_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
)

// newEnv builds a database with a home page and one site.
func newEnv(t *testing.T) (*gorm.DB, *page.Store, page.Site, *page.BasePage) {
	t.Helper()
	// The registry is process-wide, so each test starts from its own types.
	page.ResetPageTypes()
	page.RegisterPageType(&redirPage{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}, &versioning.Revision{}, &search.ContentIndex{})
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
	return db, pages, *site, home.GetBasePage()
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
	db, pages, site, home := newEnv(t)
	live := mkPage(t, pages, home, "about-us")

	id := uint(live.ID)
	both := &redirect.Redirect{SiteID: site.ID, OldPath: "/x", PageID: &id, URL: "/y"}
	if err := db.Create(both).Error; !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("two destinations = %v, want ErrInvalid", err)
	}
	none := &redirect.Redirect{SiteID: site.ID, OldPath: "/x"}
	if err := db.Create(none).Error; !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("no destination = %v, want ErrInvalid", err)
	}
	root := &redirect.Redirect{SiteID: site.ID, OldPath: "/", PageID: &id}
	if err := db.Create(root).Error; !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("the site root = %v, want ErrInvalid", err)
	}
	bad := &redirect.Redirect{SiteID: site.ID, OldPath: "/x", URL: "not a url"}
	if err := db.Create(bad).Error; !errors.Is(err, redirect.ErrInvalid) {
		t.Errorf("a junk URL = %v, want ErrInvalid", err)
	}

	clash := &redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", PageID: &id}
	if err := db.Create(clash).Error; !errors.Is(err, redirect.ErrPathInUse) {
		t.Errorf("a live page's path = %v, want ErrPathInUse", err)
	}

	first := &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "/pricing"}
	if err := db.Create(first).Error; err != nil {
		t.Fatal(err)
	}
	second := &redirect.Redirect{SiteID: site.ID, OldPath: "prices/", URL: "/other"}
	if err := db.Create(second).Error; !errors.Is(err, redirect.ErrExists) {
		t.Errorf("the same path twice = %v, want ErrExists", err)
	}

	// A chain is followed when it is resolved, so it can be stored.
	chain := &redirect.Redirect{SiteID: site.ID, OldPath: "/old-prices", URL: "/prices"}
	if err := db.Create(chain).Error; err != nil {
		t.Errorf("a URL destination naming a redirected path = %v, want accepted", err)
	}
}

func TestARedirectWouldNotWorkWhereGoTailAnswersItself(t *testing.T) {
	db, _, site, _ := newEnv(t)
	for path, refused := range map[string]bool{
		"/sitemap.xml": true, "robots.txt/": true, "/favicon.ico": true, "/admin": true, "/admin/pages": true,
		"/administration": false, "/blog/sitemap.xml": false, "/media/documents/menu.pdf": false, "/static/old.css": false,
	} {
		err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: path, URL: "/new"}).Error
		if refused != (err != nil && strings.Contains(err.Error(), "GoTail itself")) || !refused && err != nil {
			t.Errorf("a redirect for %s: %v", path, err)
		}
	}
}

func TestImportInOneTransactionSkipsTakenPaths(t *testing.T) {
	db, pages, site, _ := newEnv(t)
	paths := []string{"/one", "/two", "/one/", "/three"}
	taken := 0
	err := pages.DB().Transaction(func(tx *gorm.DB) error {
		for _, path := range paths {
			err := tx.Create(&redirect.Redirect{SiteID: site.ID, OldPath: path, URL: "/new"}).Error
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
	var stored int64
	if err := db.Model(&redirect.Redirect{}).Count(&stored).Error; err != nil || stored != 3 {
		t.Errorf("stored %d redirects (%v), want 3", stored, err)
	}
}

func TestCreateRefusesSelfRedirect(t *testing.T) {
	db, pages, site, home := newEnv(t)
	target := mkPage(t, pages, home, "about")
	targetID := uint(target.ID)

	self := &redirect.Redirect{SiteID: site.ID, OldPath: "/about", PageID: &targetID}
	err := db.Create(self).Error
	// Either refusal is right. The path is checked first.
	if !errors.Is(err, redirect.ErrPathInUse) && !errors.Is(err, redirect.ErrSelf) {
		t.Fatalf("a self-redirect = %v, want a refusal", err)
	}

	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/about-legacy", URL: "https://example.com"}
	if err := db.Create(rd).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(rd).Updates(map[string]any{"page_id": targetID, "url": ""}).Error; err != nil {
		t.Errorf("moving a redirect to another page = %v, want accepted", err)
	}
	var stored redirect.Redirect
	if err := db.First(&stored, rd.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PageID == nil || *stored.PageID != targetID || stored.URL != "" {
		t.Errorf("after the update the redirect is %+v", stored)
	}
}

// A browser remembers a permanent redirect for good, also when a temporary one on the way is long gone.
func TestAChainIsPermanentOnlyIfAllOfItIs(t *testing.T) {
	db, pages, site, home := newEnv(t)
	about := mkPage(t, pages, home, "about").ID
	for end, last := range map[string]redirect.Redirect{"page": {PageID: &about}, "address": {URL: "https://example.com/"}} {
		for _, temporary := range [][3]bool{{}, {true, false, false}, {false, true, false}, {false, false, true}, {true, true, true}} {
			path := fmt.Sprintf("/%s-%t-%t-%t", end, temporary[0], temporary[1], temporary[2])
			for i, r := range []redirect.Redirect{{OldPath: path, URL: path + "/2"}, {OldPath: path + "/2", URL: path + "/3"}, last} {
				if i == 2 {
					r.OldPath = path + "/3"
				}
				r.SiteID, r.Temporary = site.ID, temporary[i]
				if err := db.Create(&r).Error; err != nil {
					t.Fatal(err)
				}
			}
			got, ok := redirect.Resolve(db, site.ID, path)
			if want := temporary != [3]bool{}; !ok || got.Temporary != want {
				t.Errorf("%s leads to %+v (%v), want temporary %v", path, got, ok, want)
			}
		}
	}
}

func TestAChainEndsAtAPageThatIsOnline(t *testing.T) {
	db, pages, site, home := newEnv(t)
	for _, r := range []redirect.Redirect{{OldPath: "/old-shop", URL: "/shop"}, {OldPath: "/shop", URL: "/store"}} {
		r.SiteID = site.ID
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"/store", "/shop"} {
		if got, ok := redirect.Resolve(db, site.ID, "/old-shop"); !ok || got.Target() != want {
			t.Errorf("/old-shop leads to %+v (%v), want %s", got, ok, want)
		}
		if want == "/store" {
			mkPage(t, pages, home, "shop")
		}
	}
}

func TestSitesWithTheSameFrontPageShareTheirRedirects(t *testing.T) {
	db, pages, main, home := newEnv(t)
	about := mkPage(t, pages, home, "about")
	www, other := page.Site{Hostname: "www.example.com", RootPageID: home.ID}, page.Site{Hostname: "about.example.com", RootPageID: about.ID}
	for _, site := range []*page.Site{&www, &other} {
		if err := pages.DB().Create(site).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []redirect.Redirect{
		{SiteID: main.ID, OldPath: "/about-us", PageID: &about.ID}, {SiteID: main.ID, OldPath: "/both", URL: "/of-main"}, {SiteID: www.ID, OldPath: "/both", URL: "/of-www"},
	} {
		if err := db.Create(&r).Error; err != nil {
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
		if got, _ := redirect.Resolve(db, c.site.ID, c.path); got.Target() != c.want {
			t.Errorf("%s%s leads to %q, want %q", c.site.Hostname, c.path, got.Target(), c.want)
		}
	}
}

func TestResolve(t *testing.T) {
	db, pages, site, home := newEnv(t)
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

	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/about-us-legacy", PageID: &targetID}).Error; err != nil {
		t.Fatal(err)
	}
	res, ok := redirect.Resolve(db, site.ID, "/about-us-legacy")
	if !ok || res.PageID != targetID || res.Path != "/about" || res.Temporary {
		t.Fatalf("page redirect resolved to %+v (ok=%v), want /about", res, ok)
	}
	if _, ok := redirect.Resolve(db, site.ID, "/about-us-legacy/?utm=x"); !ok {
		t.Error("a path with a query string did not resolve")
	}

	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "https://example.com/pricing", Temporary: true}).Error; err != nil {
		t.Fatal(err)
	}
	res, ok = redirect.Resolve(db, site.ID, "/prices")
	if !ok || res.URL != "https://example.com/pricing" || !res.Temporary {
		t.Fatalf("URL redirect resolved to %+v (ok=%v)", res, ok)
	}

	// A chain ends at its last destination.
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/middle"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/middle", URL: "https://example.com/final"}).Error; err != nil {
		t.Fatal(err)
	}
	res, ok = redirect.Resolve(db, site.ID, "/old")
	if !ok || res.URL != "https://example.com/final" || res.Temporary {
		t.Fatalf("a chain resolved to %+v (ok=%v), want the end of the chain", res, ok)
	}

	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/moved-page", PageID: &targetID, Temporary: true}).Error; err != nil {
		t.Fatal(err)
	}
	res, ok = redirect.Resolve(db, site.ID, "/moved-page")
	if !ok || res.PageID != targetID || res.Path != "/about" || !res.Temporary {
		t.Fatalf("a page destination resolved to %+v (ok=%v)", res, ok)
	}

	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/start", PageID: &homeID}).Error; err != nil {
		t.Fatal(err)
	}
	res, ok = redirect.Resolve(db, site.ID, "/start")
	if !ok || res.Path != "/" {
		t.Fatalf("a redirect to the site root resolved to %+v (ok=%v), want /", res, ok)
	}

	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/loop-a", URL: "/loop-b"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/loop-b", URL: "/loop-a"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := redirect.Resolve(db, site.ID, "/loop-a"); ok {
		t.Error("a loop resolved to something")
	}

	// Create refuses a draft as destination, so this goes around GoTail.
	if err := db.Exec("INSERT INTO gotail_redirects (site_id, old_path, page_id) VALUES (?, '/soon', ?)", site.ID, draftID).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := redirect.Resolve(db, site.ID, "/soon"); ok {
		t.Error("a redirect to an unpublished page resolved")
	}

	vanishes := mkPage(t, pages, home, "vanishes")
	if err := db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/vanished", PageID: uintPtr(uint(vanishes.ID))}).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := redirect.Resolve(db, site.ID, "/vanished"); !ok {
		t.Fatal("a redirect to a published page did not resolve")
	}
	if err := pages.DeletePage(ctx, vanishes, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := redirect.Resolve(db, site.ID, "/vanished"); ok {
		t.Error("a redirect to a deleted page resolved")
	}

	if _, ok := redirect.Resolve(db, site.ID, "/never-existed"); ok {
		t.Error("a path with no redirect resolved")
	}
	if _, ok := redirect.Resolve(db, 0, "/about-us"); ok {
		t.Error("a redirect resolved with no site")
	}
}

func TestEveryWayToChangeARedirectIsChecked(t *testing.T) {
	db, pages, site, home := newEnv(t)
	live := mkPage(t, pages, home, "about-us")
	first := redirect.Redirect{SiteID: site.ID, OldPath: "/old", URL: "/new"}
	second := redirect.Redirect{SiteID: site.ID, OldPath: "/older", URL: "/new"}
	if err := db.Create([]*redirect.Redirect{&first, &second}).Error; err != nil || first.ID == 0 || second.ID == 0 {
		t.Fatalf("a list: %v, with the IDs %d and %d", err, first.ID, second.ID)
	}
	all := func() (found []redirect.Redirect) {
		t.Helper()
		if err := db.Order("id").Find(&found).Error; err != nil {
			t.Fatal(err)
		}
		return found
	}
	before := fmt.Sprint(all())
	save := func(change func(r *redirect.Redirect)) error {
		r := first
		change(&r)
		return db.Save(&r).Error
	}
	for what, c := range map[string]struct {
		err  error
		want error
	}{
		"Save with a script":           {save(func(r *redirect.Redirect) { r.URL = "javascript:alert(1)" }), redirect.ErrInvalid},
		"Save with no destination":     {save(func(r *redirect.Redirect) { r.URL = "" }), redirect.ErrInvalid},
		"Save without a site":          {save(func(r *redirect.Redirect) { r.SiteID = 0 }), redirect.ErrInvalid},
		"Save with the path of a page": {save(func(r *redirect.Redirect) { r.OldPath = "about-us/" }), redirect.ErrPathInUse},
		"Save with a taken path":       {save(func(r *redirect.Redirect) { r.OldPath = "older" }), redirect.ErrExists},
		"Update":                       {db.Model(&first).Update("url", "nothing").Error, redirect.ErrInvalid},
		"Update with a condition":      {db.Model(&redirect.Redirect{}).Where("old_path = ?", "/old").Update("url", "nothing").Error, redirect.ErrInvalid},
		"Updates with a map":           {db.Model(&first).Updates(map[string]any{"old_path": "/about-us"}).Error, redirect.ErrPathInUse},
		"Updates with a struct":        {db.Model(&first).Updates(redirect.Redirect{PageID: &live.ID}).Error, redirect.ErrInvalid}, // it has a URL
		"UpdateColumn":                 {db.Model(&first).UpdateColumn("url", "nothing").Error, redirect.ErrInvalid},
		"a list with a wrong one":      {db.Create([]redirect.Redirect{{SiteID: site.ID, OldPath: "/fine", URL: "/new"}, {SiteID: site.ID, OldPath: "/wrong"}}).Error, redirect.ErrInvalid},
		"no condition":                 {db.Model(&redirect.Redirect{}).Update("url", "/all").Error, gorm.ErrMissingWhereClause},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, want %v", what, c.err, c.want)
		}
	}
	if now := fmt.Sprint(all()); now != before {
		t.Errorf("what was refused is stored:\n%s\nand before it was\n%s", now, before)
	}

	// What is fine is stored in the form that visitors ask for.
	first = all()[0]
	first.OldPath = "https://example.com/Prices/?utm_source=mail"
	if err := db.Save(&first).Error; err != nil || first.OldPath != "/Prices" || all()[0].OldPath != "/Prices" {
		t.Errorf("Save: %v, with the path %q, and %q is stored", err, first.OldPath, all()[0].OldPath)
	}
	if done := db.Model(&redirect.Redirect{}).Where("url = ?", "/new").Update("temporary", true); done.Error != nil || done.RowsAffected != 2 || !all()[0].Temporary || !all()[1].Temporary {
		t.Errorf("changing all: %v, %d rows, now %+v", done.Error, done.RowsAffected, all())
	}
	third := redirect.Redirect{ID: 70, SiteID: site.ID, OldPath: "third", URL: "/new"}
	if err := db.Save(&third).Error; err != nil || len(all()) != 3 || all()[2].ID != 70 || all()[2].OldPath != "/third" {
		t.Errorf("Save with a new ID: %v, now %+v", err, all())
	}
	again := []redirect.Redirect{{SiteID: site.ID, OldPath: "/older", URL: "/x"}, {SiteID: site.ID, OldPath: "/fourth", URL: "/x"}}
	if done := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&again); done.Error != nil || again[0].ID != 0 || again[1].ID == 0 || len(all()) != 4 {
		t.Errorf("an import that passes over what is there: %v, %+v", done.Error, again)
	}
	one := redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", URL: "/x"} // where a page is
	if done := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&one); done.Error != nil || done.RowsAffected != 0 || one.ID != 0 || len(all()) != 4 {
		t.Errorf("one that passes over what is there: %v, %d rows, %+v", done.Error, done.RowsAffected, one)
	}
	if done := db.Where("old_path LIKE ?", "/%").Delete(&redirect.Redirect{}); done.Error != nil || done.RowsAffected != 4 || len(all()) != 0 {
		t.Errorf("deleting all: %v, %d rows, %d are left", done.Error, done.RowsAffected, len(all()))
	}
}

// A redirect may lead to a page that somebody has taken offline since. It can still be changed.
func TestARedirectToADraftCanBeChanged(t *testing.T) {
	db, pages, site, home := newEnv(t)
	live := mkPage(t, pages, home, "about-us")
	rd := redirect.Redirect{SiteID: site.ID, OldPath: "/old", PageID: &live.ID}
	p, err := pages.GetMaterialized(t.Context(), live.ID)
	if err := errors.Join(err, db.Create(&rd).Error, pages.Unpublish(t.Context(), p)); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&rd).Update("temporary", true).Error; err != nil {
		t.Errorf("another field: %v", err)
	}
	if err := db.Model(&rd).Update("old_path", "/oldest").Error; err == nil {
		t.Error("with another path it is a new redirect, and that one needs a published page")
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
	if got, ok := redirect.Resolve(db, 1, "/nothing-serves-this"); ok {
		t.Errorf("a path with no redirect resolved to %+v", got)
	}
}

func TestUpdateChecksTheDestination(t *testing.T) {
	db, pages, site, home := newEnv(t)
	ctx := context.Background()
	rd := &redirect.Redirect{SiteID: site.ID, OldPath: "/prices", URL: "/pricing"}
	if err := db.Create(rd).Error; err != nil {
		t.Fatal(err)
	}
	draft := &redirPage{}
	draft.Title, draft.Slug = "Draft", "draft"
	if err := pages.CreatePage(ctx, home, draft); err != nil {
		t.Fatal(err)
	}
	served := mkPage(t, pages, home, "prices")
	for name, id := range map[string]uint{"a draft": draft.ID, "the page at the old path": served.ID, "a page that is gone": 9999} {
		if err := db.Model(rd).Updates(map[string]any{"page_id": id, "url": ""}).Error; err == nil {
			t.Errorf("the redirect was sent to %s", name)
		}
	}
}
