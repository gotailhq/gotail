package seo

import (
	"encoding/xml"
	"fmt"
)

// SitemapURL is one <url> entry of a sitemap.
type SitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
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
