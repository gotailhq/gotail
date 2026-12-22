package seo

import (
	"strings"
	"testing"
	"time"
)

func TestSitemapXML(t *testing.T) {
	urls := []SitemapURL{
		{Loc: "https://example.com/about", LastMod: "2024-01-15T10:00:00Z"},
		{Loc: "https://example.com/"},
	}
	b, err := SitemapXML(urls)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`,
		"<url><loc>https://example.com/about</loc><lastmod>2024-01-15T10:00:00Z</lastmod></url>",
		"<url><loc>https://example.com/</loc></url>",
		"</urlset>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("sitemap missing %q:\n%s", want, s)
		}
	}
}

func TestSitemapFromPagesSkipsNoIndex(t *testing.T) {
	now := time.Date(2024, 3, 1, 9, 0, 0, 0, time.UTC)
	entries := []SitemapEntry{
		{URLPath: "about", LastMod: now},
		{URLPath: "hidden"}, // no lastmod
		{URLPath: "secret", NoIndex: true},
	}
	got := SitemapFromPages("https://example.com/", entries)
	if len(got) != 2 {
		t.Fatalf("got %d urls, want 2", len(got))
	}
	if got[0].Loc != "https://example.com/about" || got[1].Loc != "https://example.com/hidden" {
		t.Errorf("unexpected urls: %+v", got)
	}
	if got[0].LastMod == "" || got[1].LastMod != "" {
		t.Errorf("lastmod handling wrong: %+v", got)
	}
}

func TestRobotsTXT(t *testing.T) {
	out := RobotsTXT(RobotsConfig{
		SitemapURL: "https://example.com",
		Disallows:  []string{"/admin/"},
	})
	for _, want := range []string{"User-agent: *", "Disallow: /admin/", "Sitemap: https://example.com/sitemap.xml"} {
		if !strings.Contains(out, want) {
			t.Errorf("robots missing %q:\n%s", want, out)
		}
	}
}

func TestSEOFieldsFallbacks(t *testing.T) {
	s := SEOFields{}
	if got := s.EffectiveMetaTitle("Site"); got != "Site" {
		t.Errorf("fallback title = %q", got)
	}
	s.MetaTitle = "Page"
	if got := s.EffectiveMetaTitle("Site"); got != "Page" {
		t.Errorf("title = %q", got)
	}
	if got := s.EffectiveMetaDescription("d"); got != "d" {
		t.Errorf("fallback desc = %q", got)
	}
}
