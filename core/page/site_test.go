package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

// newSiteStore returns a store with one page at the top level.
func newSiteStore(t *testing.T) (*page.Store, *page.BasePage) {
	t.Helper()
	registerTestTypes(t)
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	s := page.NewStore(db)
	root, err := s.EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatalf("EnsureAbstractRoot: %v", err)
	}
	return s, mustCreate(t, s, root, "home").GetBasePage()
}

func TestEnsureDefaultSite(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()

	if err := s.EnsureDefaultSite(ctx, "example.com", root.ID); err != nil {
		t.Fatal(err)
	}
	site, err := s.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if site.Hostname != "example.com" || site.RootPageID != root.ID || !site.IsDefaultSite {
		t.Errorf("default site = %+v", site)
	}

	// No-op when a site already exists.
	if err := s.EnsureDefaultSite(ctx, "other.example", root.ID); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := s.DB().Model(&page.Site{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("site count = %d, want 1", count)
	}
}

func TestSiteOfARequest(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()

	if _, err := s.SiteForHost(ctx, "example.com"); !errors.Is(err, page.ErrNoSite) {
		t.Fatalf("no-site error = %v, want ErrNoSite", err)
	}

	if err := s.EnsureDefaultSite(ctx, "default.example", root.ID); err != nil {
		t.Fatal(err)
	}
	site, err := s.SiteForHost(ctx, "unknown.example")
	if err != nil {
		t.Fatal(err)
	}
	if !site.IsDefaultSite {
		t.Errorf("expected default site fallback, got %+v", site)
	}

	// Exact hostname match wins over the default; port is stripped.
	if err := s.DB().Create(&page.Site{Hostname: "exact.example", Port: 443, RootPageID: root.ID}).Error; err != nil {
		t.Fatal(err)
	}
	site, err = s.SiteForHost(ctx, "EXACT.example:443")
	if err != nil {
		t.Fatal(err)
	}
	if site.Hostname != "exact.example" || site.IsDefaultSite {
		t.Errorf("expected exact match, got %+v", site)
	}

	// Every loopback name finds the localhost site, with or without a port.
	if err := s.DB().Create(&page.Site{Hostname: "localhost", Port: 8081, RootPageID: root.ID}).Error; err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"localhost", "LOCALHOST:8081", "127.0.0.1", "127.0.0.1:8081", "::1", "[::1]:8081"} {
		site, err := s.SiteForHost(ctx, host)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if site.Hostname != "localhost" {
			t.Errorf("%s resolved to %q, want the localhost site", host, site.Hostname)
		}
	}

	// A separate store, so no earlier site can match first.
	ipStore, ipRoot := newSiteStore(t)
	if err := ipStore.DB().Create(&page.Site{Hostname: "127.0.0.1", Port: 8081, RootPageID: ipRoot.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := ipStore.SiteForHost(ctx, "localhost:8081"); err != nil || got.Hostname != "127.0.0.1" {
		t.Errorf("localhost resolved to %+v (err %v), want the 127.0.0.1 site", got, err)
	}
}

func TestSitesWithGORM(t *testing.T) {
	s, home := newSiteStore(t)
	db := s.DB()
	root, err := s.EnsureAbstractRoot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first := page.Site{Hostname: " A.Example ", SiteName: "A", RootPageID: home.ID}
	if err := db.Create(&first).Error; err != nil || first.ID == 0 || first.Hostname != "a.example" || first.Port != 80 || !first.IsDefaultSite {
		t.Fatalf("the first site: %v, %+v", err, first)
	}
	second := page.Site{Hostname: "b.example", RootPageID: home.ID}
	if err := db.Create(&second).Error; err != nil || second.IsDefaultSite {
		t.Fatalf("the second site: %v, %+v", err, second)
	}
	all := func() string {
		t.Helper()
		var found []page.Site
		if err := db.Order("id").Find(&found).Error; err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(found)
	}
	before := all()
	save := func(site page.Site, change func(site *page.Site)) error {
		change(&site)
		return db.Save(&site).Error
	}
	for what, c := range map[string]struct {
		err  error
		says string
	}{
		"no name":                  {db.Create(&page.Site{RootPageID: home.ID}).Error, "Hostname must be a name"},
		"a whole address":          {db.Create(&page.Site{Hostname: "https://c.example", RootPageID: home.ID}).Error, "Hostname must be a name"},
		"a taken name":             {db.Create(&page.Site{Hostname: "B.example", RootPageID: home.ID}).Error, "already uses the hostname b.example"},
		"no front page":            {db.Create(&page.Site{Hostname: "c.example"}).Error, "Root page is required."},
		"a front page that is not": {db.Create(&page.Site{Hostname: "c.example", RootPageID: 999}).Error, "Unknown root page."},
		"the root of all pages":    {db.Create(&page.Site{Hostname: "c.example", RootPageID: root.ID}).Error, "cannot be a site root"},
		"Save with a taken name":   {save(second, func(site *page.Site) { site.Hostname = "a.example" }), "already uses"},
		"Save without a default":   {save(first, func(site *page.Site) { site.IsDefaultSite = false }), "One site has to be the default."},
		"Update":                   {db.Model(&second).Update("hostname", "c.example/news").Error, "Hostname must be a name"},
		"Update with a condition":  {db.Model(&page.Site{}).Where("is_default_site").Update("is_default_site", false).Error, "One site has to be the default."},
		"UpdateColumn":             {db.Model(&second).UpdateColumn("root_page_id", 999).Error, "Unknown root page."},
		"Delete the default":       {db.Delete(&first).Error, "a.example is the default site."},
		"Delete all":               {db.Where("id > 0").Delete(&page.Site{}).Error, "a.example is the default site."},
		"Delete by ID":             {db.Delete(&page.Site{}, first.ID).Error, "a.example is the default site."},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", what, c.err, c.says)
		}
	}
	if now := all(); now != before {
		t.Errorf("what was refused is stored:\n%s\nand before it was\n%s", now, before)
	}

	// The running program knows a change at once.
	at := func(host string) string {
		t.Helper()
		site, err := s.SiteForHost(t.Context(), host)
		if err != nil {
			t.Fatal(err)
		}
		return site.Hostname + " " + site.SiteName
	}
	if got := at("b.example"); got != "b.example " {
		t.Errorf("the second site is %q", got)
	}
	if err := db.Model(&second).Updates(map[string]any{"hostname": "SEA.example", "site_name": "Sea"}).Error; err != nil || second.Hostname != "sea.example" || at("sea.example") != "sea.example Sea" || at("b.example") != "a.example A" {
		t.Errorf("Updates: %v, %+v, at its name is %q and at the old one %q", err, second, at("sea.example"), at("b.example"))
	}
	if err := db.Model(&second).Update("is_default_site", true).Error; err != nil || at("nobody.example") != "sea.example Sea" {
		t.Errorf("another default: %v, and %q answers for the others", err, at("nobody.example"))
	}
	if d, err := s.FindDefaultSite(t.Context()); err != nil || d.ID != second.ID {
		t.Errorf("the default is %+v, %v", d, err)
	}
	var defaults int64
	if err := db.Model(&page.Site{}).Where("is_default_site").Count(&defaults).Error; err != nil || defaults != 1 {
		t.Errorf("there are %d default sites (%v)", defaults, err)
	}
	if done := db.Delete(&first); done.Error != nil || done.RowsAffected != 1 || at("a.example") != "sea.example Sea" {
		t.Errorf("Delete: %v, %d rows, and %q answers at its name", done.Error, done.RowsAffected, at("a.example"))
	}
}

// A statement that fails leaves the transaction of a project as it was, and the rest of that can be stored.
func TestASiteThatIsRefusedInATransaction(t *testing.T) {
	s, home := newSiteStore(t)
	err := s.DB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&page.Site{Hostname: "a.example", RootPageID: home.ID}).Error; err != nil {
			return err
		}
		if err := tx.Create([]page.Site{{Hostname: "b.example", RootPageID: home.ID}, {Hostname: "not a name", RootPageID: home.ID}}).Error; err == nil {
			t.Error("a wrong name is stored")
		}
		return nil
	})
	var names []string
	if err := errors.Join(err, s.DB().Model(&page.Site{}).Pluck("hostname", &names).Error); err != nil || !slices.Equal(names, []string{"a.example"}) {
		t.Errorf("%v, and the sites are %q", err, names)
	}
}

func TestASiteIsNotDeletedInTheMomentWhenItBecomesTheDefaultOne(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()
	second := page.Site{Hostname: "b.example", RootPageID: root.ID}
	if err := errors.Join(s.DB().Create(&page.Site{Hostname: "a.example", RootPageID: root.ID}).Error, s.DB().Create(&second).Error); err != nil {
		t.Fatal(err)
	}
	var isRead atomic.Bool
	chosen := make(chan *gorm.DB, 1)
	if err := s.DB().Callback().Query().After("gorm:query").Register("test:meanwhile", func(db *gorm.DB) {
		if db.Statement.Table == "gotail_sites" && isRead.CompareAndSwap(false, true) {
			go func() { chosen <- s.DB().Model(&second).Update("is_default_site", true) }()
			time.Sleep(50 * time.Millisecond) // it is stored now, or waits
		}
	}); err != nil {
		t.Fatal(err)
	}
	deleted := s.DB().Delete(&page.Site{}, second.ID)
	if chosen := <-chosen; (deleted.RowsAffected == 1) == (chosen.RowsAffected == 1) {
		t.Errorf("deleting it says %v (%d rows), and choosing it %v (%d rows)", deleted.Error, deleted.RowsAffected, chosen.Error, chosen.RowsAffected)
	}
	if _, err := s.FindDefaultSite(ctx); err != nil {
		t.Errorf("the default site: %v", err)
	}
}

func TestRelativeURL(t *testing.T) {
	root := page.Path("root")
	cases := map[page.Path]string{
		"root":     "/",
		"root.a":   "/a",
		"root.a.b": "/a/b",
		"other.x":  "", // not under root
	}
	for path, want := range cases {
		if got := page.RelativeURL(root, path); got != want {
			t.Errorf("RelativeURL(root, %q) = %q, want %q", path, got, want)
		}
	}
}

// gormQuiet fails the test when GORM logs a missing row. First does that, Find does not.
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

// TestLookupsThatFindNothingAreQuiet: an unknown host or path must not log an error.
func TestLookupsThatFindNothingAreQuiet(t *testing.T) {
	registerTestTypes(t)
	quiet := &gormQuiet{Interface: logger.Default, t: t}
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}).Session(&gorm.Session{Logger: quiet})
	s := page.NewStore(db)
	ctx := context.Background()

	for _, host := range []string{"unknown.example", "127.0.0.1", "localhost:8081", "[::1]:8081"} {
		if _, err := s.SiteForHost(ctx, host); !errors.Is(err, page.ErrNoSite) {
			t.Errorf("%s = %v, want ErrNoSite", host, err)
		}
	}

	if _, err := s.GetPageByPath(ctx, page.Path("root.nothing.here")); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("missing page = %v, want ErrNotFound", err)
	}
}

func TestEnsureDefaultSiteChangesURLs(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	home := mustCreate(t, s, root, "home")
	url := func() string {
		t.Helper()
		p, err := s.GetPage(ctx, home.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p.URL()
	}
	if got := url(); got != "/home" {
		t.Fatalf("URL without a site = %q", got)
	}
	if err := s.EnsureDefaultSite(ctx, "localhost", home.ID); err != nil {
		t.Fatal(err)
	}
	if got := url(); got != "/" {
		t.Errorf("URL of the site's root page = %q, want /", got)
	}
}
