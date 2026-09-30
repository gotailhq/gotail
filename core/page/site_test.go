package page_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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

func TestFindSiteForRequest(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()

	if _, err := s.FindSiteForRequest(ctx, "example.com"); !errors.Is(err, page.ErrNoSite) {
		t.Fatalf("no-site error = %v, want ErrNoSite", err)
	}

	if err := s.EnsureDefaultSite(ctx, "default.example", root.ID); err != nil {
		t.Fatal(err)
	}
	// No exact match: falls back to the default site.
	site, err := s.FindSiteForRequest(ctx, "unknown.example")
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
	site, err = s.FindSiteForRequest(ctx, "EXACT.example:443")
	if err != nil {
		t.Fatal(err)
	}
	if site.Hostname != "exact.example" || site.IsDefaultSite {
		t.Errorf("expected exact match, got %+v", site)
	}

	// One spelling of the loopback host answers for the others: a site configured
	// as localhost is reached as 127.0.0.1 and as [::1], with or without a port.
	if err := s.CreateSite(ctx, &page.Site{Hostname: "localhost", Port: 8081, RootPageID: root.ID}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"localhost", "LOCALHOST:8081", "127.0.0.1", "127.0.0.1:8081", "::1", "[::1]:8081"} {
		site, err := s.FindSiteForRequest(ctx, host)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if site.Hostname != "localhost" {
			t.Errorf("%s resolved to %q, want the localhost site", host, site.Hostname)
		}
	}

	// And the same rule the other way: a site configured with the address is
	// reached by the name. Its own store, so no earlier site can match first.
	ipStore, ipRoot := newSiteStore(t)
	if err := ipStore.CreateSite(ctx, &page.Site{Hostname: "127.0.0.1", Port: 8081, RootPageID: ipRoot.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := ipStore.FindSiteForRequest(ctx, "localhost:8081"); err != nil || got.Hostname != "127.0.0.1" {
		t.Errorf("localhost resolved to %+v (err %v), want the 127.0.0.1 site", got, err)
	}
}

func TestSiteCRUD(t *testing.T) {
	s, root := newSiteStore(t)
	ctx := context.Background()

	if err := s.CreateSite(ctx, &page.Site{Hostname: "a.example", SiteName: "A", RootPageID: root.ID}); err != nil {
		t.Fatal(err)
	}
	// Duplicate hostname is rejected.
	if err := s.CreateSite(ctx, &page.Site{Hostname: "a.example", RootPageID: root.ID}); err == nil {
		t.Error("duplicate hostname accepted")
	}
	// Empty hostname is rejected.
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
	got.IsDefaultSite = true
	if err := s.UpdateSite(ctx, *got); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.GetSite(ctx, got.ID)
	if err != nil || fresh.SiteName != "A2" || !fresh.IsDefaultSite {
		t.Errorf("after update = %+v, err=%v", fresh, err)
	}

	if err := s.DeleteSite(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSite(ctx, got.ID); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("after delete error = %v, want ErrNotFound", err)
	}
}

func TestRelativeURL(t *testing.T) {
	root := page.Ltree("root")
	cases := map[page.Ltree]string{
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

// gormQuiet fails a test when gorm reports a query error. It keeps the rule "a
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

// TestLookupsThatFindNothingAreQuiet: the lookups a request makes when nothing
// matches — a host no site claims, a URL no page serves — answer without a line in
// the query log. Before this, a request to a hostname other than the site's own
// logged a miss on every visit, and so did every 404.
func TestLookupsThatFindNothingAreQuiet(t *testing.T) {
	registerTestTypes(t)
	quiet := &gormQuiet{Interface: logger.Default, t: t}
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}).Session(&gorm.Session{Logger: quiet})
	s := page.NewStore(db)
	ctx := context.Background()

	for _, host := range []string{"unknown.example", "127.0.0.1", "localhost:8081", "[::1]:8081"} {
		if _, err := s.FindSiteForRequest(ctx, host); !errors.Is(err, page.ErrNoSite) {
			t.Errorf("%s = %v, want ErrNoSite", host, err)
		}
	}

	if _, err := s.GetPageByPath(ctx, page.Ltree("root.nothing.here")); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("missing page = %v, want ErrNotFound", err)
	}
}
