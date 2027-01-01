package page_test

import (
	"context"
	"testing"
	"time"

	"gotail.org/core/page"
)

func TestURLsWithSeveralSites(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	s.SetBaseURL("https://main.example/")

	home, shop := mustCreate(t, s, root, "home"), mustCreate(t, s, root, "shop")
	about, cart := mustCreate(t, s, home.GetBasePage(), "about"), mustCreate(t, s, shop.GetBasePage(), "cart")
	stray := mustCreate(t, s, root, "stray")
	if err := s.DB().Create(&page.Site{Hostname: "main.example", RootPageID: home.ID, IsDefaultSite: true}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(p *page.BasePage, url, absolute string) {
		t.Helper()
		stored, err := s.GetPage(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := stored.URL(); got != url {
			t.Errorf("URL of %s = %q, want %q", p.Slug, got, url)
		}
		if got := stored.AbsoluteURL(); got != absolute {
			t.Errorf("AbsoluteURL of %s = %q, want %q", p.Slug, got, absolute)
		}
	}
	check(about.GetBasePage(), "/about", "https://main.example/about")
	check(cart.GetBasePage(), "", "")

	second := page.Site{Hostname: "shop.example", RootPageID: shop.ID}
	if err := s.DB().Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	// A path would lead to the wrong site from a page of the other one.
	check(home.GetBasePage(), "https://main.example/", "https://main.example/")
	check(about.GetBasePage(), "https://main.example/about", "https://main.example/about")
	check(shop.GetBasePage(), "https://shop.example/", "https://shop.example/")
	check(cart.GetBasePage(), "https://shop.example/cart", "https://shop.example/cart")
	check(stray.GetBasePage(), "", "")

	second.Port = 8443
	if err := s.DB().Save(&second).Error; err != nil {
		t.Fatal(err)
	}
	check(cart.GetBasePage(), "http://shop.example:8443/cart", "http://shop.example:8443/cart")

	second.Port, second.IsDefaultSite = 0, true
	if err := s.DB().Save(&second).Error; err != nil {
		t.Fatal(err)
	}
	check(about.GetBasePage(), "https://main.example/about", "https://main.example/about")
	check(cart.GetBasePage(), "https://shop.example/cart", "https://shop.example/cart")
	for host, want := range map[string]string{"main.example": "https://main.example", "shop.example": "https://shop.example", "other.example": "https://shop.example"} {
		if site, err := s.SiteForHost(ctx, host); err != nil || site.Origin != want {
			t.Errorf("the origin at %s is %q (%v), want %q", host, site.Origin, err, want)
		}
	}
}

func TestSitesShareThePort(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	s.SetBaseURL("http://localhost:8080")
	home, sea := mustCreate(t, s, root, "home"), mustCreate(t, s, root, "sea")
	for host, want := range map[string]struct {
		root uint
		port int
		url  string
	}{
		"localhost":      {home.ID, 0, "http://localhost:8080/"},
		"sea.localhost":  {sea.ID, 0, "http://sea.localhost:8080/"},
		"safe.localhost": {mustCreate(t, s, root, "safe").ID, 443, "https://safe.localhost/"},
		"own.localhost":  {mustCreate(t, s, root, "own").ID, 9090, "http://own.localhost:9090/"},
	} {
		if err := s.DB().Create(&page.Site{Hostname: host, RootPageID: want.root, Port: want.port}).Error; err != nil {
			t.Fatal(err)
		}
		defer func() {
			if p, err := s.GetPage(ctx, want.root); err != nil || p.URL() != want.url {
				t.Errorf("the address of %s is %q (%v), want %q", host, p.URL(), err, want.url)
			}
		}()
	}
}

func TestSiteForHost(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	if _, err := s.SiteForHost(ctx, "any.example"); err != page.ErrNoSite {
		t.Errorf("without sites the error is %v, want ErrNoSite", err)
	}
	home, shop := mustCreate(t, s, root, "home"), mustCreate(t, s, root, "shop")
	for _, site := range []page.Site{
		{Hostname: "main.example", RootPageID: home.ID, IsDefaultSite: true},
		{Hostname: "::1", RootPageID: shop.ID},
		{Hostname: "2001:db8::1", RootPageID: shop.ID},
		{Hostname: "shop.example", RootPageID: shop.ID},
	} {
		if err := s.DB().Create(&site).Error; err != nil {
			t.Fatal(err)
		}
	}
	for host, want := range map[string]string{
		"shop.example:":      "shop.example",
		"main.example:8080":  "main.example",
		"[::1]:8080":         "::1",
		"localhost":          "::1",
		"[2001:db8::1]:8080": "2001:db8::1",
		"[2001:db8::2]:8080": "main.example",
		"unknown.example":    "main.example",
	} {
		got, err := s.SiteForHost(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		if got.Hostname != want {
			t.Errorf("%s is served by %s, want %s", host, got.Hostname, want)
		}
	}
	if got, _ := s.SiteForHost(ctx, "localhost"); got.RootPath != shop.Path {
		t.Errorf("the root path is %s, want %s", got.RootPath, shop.Path)
	}

	// Another process, or SQL, changes the table: this one is told, or notices after a while.
	for i, notice := range []func(){func() { s.ReloadSites(ctx) }, func() { page.SetMaxSiteAge(0) }} {
		root := []*page.BasePage{home.GetBasePage(), shop.GetBasePage()}[i]
		if err := s.DB().Exec("UPDATE gotail_sites SET root_page_id = ? WHERE hostname = '::1'", root.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got, _ := s.SiteForHost(ctx, "localhost"); got.RootPath == root.Path {
			t.Error("the sites are read at every request")
		}
		notice()
		if got, _ := s.SiteForHost(ctx, "localhost"); got.RootPath != root.Path {
			t.Errorf("the root path is still %s, want %s", got.RootPath, root.Path)
		}
	}
	page.SetMaxSiteAge(5 * time.Second)
}
