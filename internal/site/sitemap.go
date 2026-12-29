package site

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/seo"
)

// perSitemap is how many addresses a sitemap may have. A larger site has several, and /sitemap.xml says where they are.
const perSitemap = 50_000

func (h *Handler) sitemap(w http.ResponseWriter, r *http.Request) {
	site, err := h.site(r)
	if err != nil {
		h.failed(w, r, err)
		return
	}
	var pages []page.BasePage
	some := h.DB.WithContext(r.Context()).Scopes(site.Pages).Select("path", "content_type", "updated_at") // there may be thousands
	if err := some.Order("path").Find(&pages, "live AND NOT no_index").Error; err != nil {
		h.serverError(w, r, err)
		return
	}
	at := strings.TrimRight(origin(r, site), "/")
	urls := make([]seo.SitemapURL, 0, len(pages))
	for _, p := range pages {
		url := page.RelativeURL(site.RootPath, p.Path)
		if url == "" || !page.HasTemplate(p.ContentType) {
			continue
		}
		entry := seo.SitemapURL{Loc: at + url}
		if !p.UpdatedAt.IsZero() {
			entry.LastMod = p.UpdatedAt.UTC().Format(time.RFC3339)
		}
		urls = append(urls, entry)
	}
	parts := slices.Collect(slices.Chunk(urls, perSitemap))
	part, _ := strconv.Atoi(r.URL.Query().Get("part"))
	if part < 0 || part > len(parts) {
		h.notFound(w, r)
		return
	}
	if part > 0 {
		urls = parts[part-1]
	}
	var body []byte
	if len(urls) > perSitemap {
		body, err = sitemapIndex(at, len(parts))
	} else {
		body, err = seo.SitemapXML(urls)
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	writeBody(w, http.StatusOK, "application/xml; charset=utf-8", body)
}

func sitemapIndex(at string, parts int) ([]byte, error) {
	index := struct {
		XMLName xml.Name         `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 sitemapindex"`
		Parts   []seo.SitemapURL `xml:"sitemap"`
	}{}
	for i := range parts {
		index.Parts = append(index.Parts, seo.SitemapURL{Loc: fmt.Sprintf("%s/sitemap.xml?part=%d", at, i+1)})
	}
	body, err := xml.Marshal(index)
	return append([]byte(xml.Header), body...), err
}

func (h *Handler) robots(w http.ResponseWriter, r *http.Request) {
	site, err := h.site(r)
	if err != nil && !errors.Is(err, page.ErrNotFound) {
		h.serverError(w, r, err)
		return
	}
	body := fmt.Sprintf("User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", origin(r, site))
	writeBody(w, http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}

// origin is the site's public address, or the request's own when none is configured.
func origin(r *http.Request, site page.SiteTree) string {
	if site.Origin != "" {
		return site.Origin
	}
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}
