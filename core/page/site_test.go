package page_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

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
	return s, root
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
	if err := s.CreateSite(ctx, &page.Site{Hostname: "exact.example", Port: 443, RootPageID: root.ID}); err != nil {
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
	if err := s.CreateSite(ctx, &page.Site{Hostname: "localhost", Port: 8081, RootPageID: root.ID}); err != nil {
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
	if err := ipStore.CreateSite(ctx, &page.Site{Hostname: "127.0.0.1", Port: 8081, RootPageID: ipRoot.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := ipStore.SiteForHost(ctx, "localhost:8081"); err != nil || got.Hostname != "127.0.0.1" {
		t.Errorf("localhost resolved to %+v (err %v), want the 127.0.0.1 site", got, err)
	}
}

func TestSiteCRUD(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()

	if err := s.CreateSite(ctx, &page.Site{Hostname: "a.example", SiteName: "A", RootPageID: root.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, &page.Site{Hostname: "a.example", RootPageID: root.ID}); err == nil {
		t.Error("duplicate hostname accepted")
	}
	if err := s.CreateSite(ctx, &page.Site{RootPageID: root.ID}); err == nil {
		t.Error("empty hostname accepted")
	}

	sites, err := s.ListSites(ctx)
	if err != nil || len(sites) != 1 {
		t.Fatalf("list = %d sites, err=%v", len(sites), err)
	}
	got, err := s.GetSite(ctx, sites[0].ID)
	if err != nil || got.Hostname != "a.example" {
		t.Fatalf("get = %+v, err=%v", got, err)
	}

	got.SiteName = "A2"
	if err := s.UpdateSite(ctx, *got); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.GetSite(ctx, got.ID)
	if err != nil || fresh.SiteName != "A2" || !fresh.IsDefaultSite {
		t.Errorf("after update = %+v, err=%v", fresh, err)
	}
	fresh.IsDefaultSite = false
	if err := s.UpdateSite(ctx, *fresh); err == nil {
		t.Error("the last default site can stop being one")
	}
	if err := s.DeleteSite(ctx, got.ID); err == nil {
		t.Error("the default site can be deleted")
	}

	second := page.Site{Hostname: "b.example", RootPageID: root.ID, IsDefaultSite: true}
	if err := s.CreateSite(ctx, &second); err != nil {
		t.Fatal(err)
	}
	if d, err := s.FindDefaultSite(ctx); err != nil || d.ID != second.ID {
		t.Errorf("the default is %+v, %v", d, err)
	}
	if first, err := s.GetSite(ctx, got.ID); err != nil || first.IsDefaultSite {
		t.Errorf("there are two default sites: %+v, %v", first, err)
	}
	if err := s.UpdateSite(ctx, page.Site{ID: 99, Hostname: "c.example"}); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("updating a site that is gone: %v", err)
	}
	if err := s.DeleteSite(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSite(ctx, got.ID); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("after delete error = %v, want ErrNotFound", err)
	}
}

func TestASiteIsNotDeletedInTheMomentWhenItBecomesTheDefaultOne(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()
	second := page.Site{Hostname: "b.example", RootPageID: root.ID}
	if err := errors.Join(s.CreateSite(ctx, &page.Site{Hostname: "a.example", RootPageID: root.ID}), s.CreateSite(ctx, &second)); err != nil {
		t.Fatal(err)
	}
	second.IsDefaultSite = true
	var isRead atomic.Bool
	chosen := make(chan error, 1)
	if err := s.DB().Callback().Query().After("gorm:query").Register("test:meanwhile", func(db *gorm.DB) {
		if db.Statement.Table == "gotail_sites" && isRead.CompareAndSwap(false, true) {
			go func() { chosen <- s.UpdateSite(ctx, second) }()
			time.Sleep(50 * time.Millisecond) // it is stored now, or waits
		}
	}); err != nil {
		t.Fatal(err)
	}
	deleted := s.DeleteSite(ctx, second.ID)
	if chosen := <-chosen; (deleted == nil) == (chosen == nil) {
		t.Errorf("deleting it says %v, and choosing it %v", deleted, chosen)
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
