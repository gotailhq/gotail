package seo

import (
	"strings"
	"testing"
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
