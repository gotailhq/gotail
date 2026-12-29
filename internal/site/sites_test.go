package site_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
)

type dataPage struct {
	page.BasePage `gorm:"embedded"`
}

func (dataPage) ContentType() string          { return "test.DataPage" }
func (dataPage) AllowedParentTypes() []string { return nil }
func (dataPage) AllowedChildTypes() []string  { return nil }
func (dataPage) TemplatePath() string         { return "" }

// addSecondSite publishes /shop as the root of shop.example, with /cart below it.
func addSecondSite(t *testing.T, db *gorm.DB) (shopSite page.Site, cart *page.BasePage) {
	t.Helper()
	ctx := context.Background()
	pages := page.NewStore(db)
	top, err := pages.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(parent *page.BasePage, title, slug string) *page.BasePage {
		p := &testPage{}
		p.Title, p.Slug = title, slug
		if err := pages.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		if err := pages.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p.GetBasePage()
	}
	shop := publish(top, "Shop", "shop")
	cart = publish(shop, "Cart", "cart")
	shopSite = page.Site{Hostname: "shop.example", RootPageID: shop.ID, SiteName: "Shop"}
	if err := pages.CreateSite(ctx, &shopSite); err != nil {
		t.Fatal(err)
	}
	return shopSite, cart
}

func getFrom(mux http.Handler, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestASecondSite(t *testing.T) {
	mux, redirects, db, mainSite, hello := newServingEnv(t, true)
	shopSite, cart := addSecondSite(t, db)
	ctx := context.Background()

	if w := getFrom(mux, "shop.example", "/cart"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Cart") {
		t.Errorf("shop.example/cart = %d", w.Code)
	}
	if w := getFrom(mux, "example.com", "/cart"); w.Code != http.StatusNotFound {
		t.Errorf("example.com/cart = %d, want 404", w.Code)
	}

	pages := page.NewStore(db)
	pages.SetBaseURL("https://example.com")
	page.UseDefaultStore(pages)
	t.Cleanup(func() { page.UseDefaultStore(nil) })
	for _, tc := range []struct {
		site   page.Site
		target *page.BasePage
		want   string
	}{
		{shopSite, cart, "/cart"},
		{shopSite, hello, "https://example.com/hello"},
		{mainSite, cart, "https://shop.example/cart"},
		{mainSite, hello, "/hello"},
	} {
		id := tc.target.ID
		old := "/old-" + tc.target.Slug
		if err := redirects.Create(ctx, &redirect.Redirect{SiteID: tc.site.ID, OldPath: old, PageID: &id}); err != nil {
			t.Fatal(err)
		}
		w := getFrom(mux, tc.site.Hostname, old)
		if got := w.Header().Get("Location"); w.Code != http.StatusMovedPermanently || got != tc.want {
			t.Errorf("%s%s answers %d to %q, want 301 to %q", tc.site.Hostname, old, w.Code, got, tc.want)
		}
	}

	sitemap := getFrom(mux, "shop.example", "/sitemap.xml").Body.String()
	if !strings.Contains(sitemap, "<loc>https://shop.example/cart</loc>") || strings.Contains(sitemap, "hello") {
		t.Errorf("the sitemap of shop.example is %s", sitemap)
	}
	if robots := getFrom(mux, "shop.example", "/robots.txt").Body.String(); !strings.Contains(robots, "Sitemap: https://shop.example/sitemap.xml") {
		t.Errorf("the robots.txt of shop.example is %s", robots)
	}
}

func TestSitemapLeavesOutPagesWithoutATemplate(t *testing.T) {
	mux, _, db, mainSite, _ := newServingEnv(t, false)
	page.RegisterPageType(&dataPage{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pages := page.NewStore(db)
	home, err := pages.GetPage(ctx, mainSite.RootPageID)
	if err != nil {
		t.Fatal(err)
	}
	data := &dataPage{}
	data.Title, data.Slug = "Data", "data"
	if err := pages.CreatePage(ctx, home, data); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, data); err != nil {
		t.Fatal(err)
	}
	if w := getFrom(mux, "example.com", "/data"); w.Code != http.StatusNotFound {
		t.Fatalf("/data = %d, want 404", w.Code)
	}
	if body := getFrom(mux, "example.com", "/sitemap.xml").Body.String(); strings.Contains(body, "/data") || !strings.Contains(body, "/hello") {
		t.Errorf("sitemap = %s", body)
	}
}

// Another server gives the front page a new slug, and shares no cache with this one.
func TestTheFrontPageGetsANewSlugOnAnotherServer(t *testing.T) {
	mux, _, db, _, _ := newServingEnv(t, true)
	queries := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:count", func(*gorm.DB) { queries++ }); err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{"/hello", "/hello", "/"} {
		if i == 1 {
			if err := db.Exec("UPDATE gotail_pages SET path = replace(path, 'root.home', 'root.start')").Error; err != nil {
				t.Fatal(err)
			}
		}
		if w := getFrom(mux, "example.com", path); w.Code != http.StatusOK {
			t.Errorf("visit %d: %s = %d, want 200", i, path, w.Code)
		}
	}
	queries = 0
	for range 10 {
		if w := getFrom(mux, "example.com", "/nothing"); w.Code != http.StatusNotFound {
			t.Errorf("/nothing = %d, want 404", w.Code)
		}
	}
	if queries > 10*2+3 {
		t.Errorf("10 pages that are not there take %d queries, so the sites are read each time", queries)
	}
}

// A sitemap may have 50,000 addresses.
func TestTheSitemapOfALargeSiteIsInParts(t *testing.T) {
	mux, _, db, _, _ := newServingEnv(t, false) // with two pages
	err := db.Exec(`INSERT INTO gotail_pages (path, depth, title, slug, content_type, live)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 49999)
		SELECT 'root.home.hello.p' || i, 3, 'P', 'p' || i, 'test.TestPage', true FROM n`).Error
	if err != nil {
		t.Fatal(err)
	}
	sitemap := func(query string, addresses int) string {
		t.Helper()
		w := getFrom(mux, "example.com", "/sitemap.xml"+query)
		body := w.Body.String()
		if n := strings.Count(body, "<url>"); w.Code != http.StatusOK || n != addresses {
			t.Errorf("/sitemap.xml%s = %d with %d addresses, want %d", query, w.Code, n, addresses)
		}
		return body
	}
	const parts = `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<sitemap><loc>https://example.com/sitemap.xml?part=1</loc></sitemap><sitemap><loc>https://example.com/sitemap.xml?part=2</loc></sitemap></sitemapindex>`
	if index := sitemap("", 0); !strings.HasSuffix(index, parts) {
		t.Errorf("the index is %.500s", index)
	}
	if first, last := sitemap("?part=1", 50_000), sitemap("?part=2", 1); !strings.Contains(first, "<loc>https://example.com/</loc>") || !strings.Contains(last, "/hello/p9999<") {
		t.Errorf("the parts begin with %.200s and %.200s", first, last)
	}
	if w := getFrom(mux, "example.com", "/sitemap.xml?part=3"); w.Code != http.StatusNotFound {
		t.Errorf("a part that is not there = %d, want 404", w.Code)
	}
	if err := db.Exec("UPDATE gotail_pages SET live = false WHERE slug = 'p1'").Error; err != nil {
		t.Fatal(err)
	}
	sitemap("", 50_000)
}

func TestADatabaseErrorIsNotAMissingPage(t *testing.T) {
	mux, _, db, _, _ := newServingEnv(t, true)
	if w := getFrom(mux, "example.com", "/hello"); w.Code != http.StatusOK {
		t.Fatalf("/hello = %d", w.Code)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	for _, path := range []string{"/", "/hello", "/sitemap.xml"} {
		if w := getFrom(mux, "example.com", path); w.Code != http.StatusInternalServerError {
			t.Errorf("with the database gone %s = %d, want 500", path, w.Code)
		}
	}
}
