package seo

import (
	"encoding/xml"
	"fmt"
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
	type entry struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod,omitempty"`
	}

	out := make([]byte, 0, 256+len(urls)*96)
	out = append(out, `<?xml version="1.0" encoding="UTF-8"?>`...)
	out = append(out, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`...)
	for _, u := range urls {
		e := entry{Loc: u.Loc}
		if u.LastMod != "" {
			if t, err := time.Parse(time.RFC3339, u.LastMod); err == nil {
				e.LastMod = t.Format("2006-01-02")
			} else {
				e.LastMod = u.LastMod
			}
		}
		b, err := xml.Marshal(e)
		if err != nil {
			return nil, fmt.Errorf("seo: marshaling sitemap entry: %w", err)
		}
		out = append(out, b...)
	}
	out = append(out, `</urlset>`...)
	return out, nil
}

// SitemapFromPages builds the sitemap URL list from live pages. baseURL is
// the public origin (e.g. "https://example.com"). Pages with NoIndex set are
// skipped (no_index field).
func SitemapFromPages(baseURL string, entries []SitemapEntry) []SitemapURL {
	out := make([]SitemapURL, 0, len(entries))
	for _, e := range entries {
		if e.NoIndex {
			continue
		}
		u := SitemapURL{Loc: baseURL + "/" + e.URLPath}
		if !e.LastMod.IsZero() {
			u.LastMod = e.LastMod.UTC().Format(time.RFC3339)
		}
		out = append(out, u)
	}
	return out
}
