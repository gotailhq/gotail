package seo

import (
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

// SitemapURL is one <url> entry of a sitemap.
type SitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// SitemapEntry is the input row for sitemap generation.
type SitemapEntry struct {
	URLPath string
	LastMod time.Time
	NoIndex bool
}

// SitemapXML renders the standard XML sitemap document.
func SitemapXML(urls []SitemapURL) ([]byte, error) {
	doc := struct {
		XMLName xml.Name     `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []SitemapURL `xml:"url"`
	}{URLs: urls}
	body, err := xml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("seo: rendering the sitemap: %w", err)
	}
	return append([]byte(xml.Header), body...), nil
}

// SitemapFromPages builds the sitemap URL list, skipping pages marked NoIndex. baseURL is
// the public origin (e.g. "https://example.com").
func SitemapFromPages(baseURL string, entries []SitemapEntry) []SitemapURL {
	out := make([]SitemapURL, 0, len(entries))
	for _, e := range entries {
		if e.NoIndex {
			continue
		}
		u := SitemapURL{Loc: strings.TrimRight(baseURL, "/") + "/" + e.URLPath}
		if !e.LastMod.IsZero() {
			u.LastMod = e.LastMod.UTC().Format(time.RFC3339)
		}
		out = append(out, u)
	}
	return out
}
