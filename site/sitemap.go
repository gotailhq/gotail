package site

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/seo"
)

func (h *Handler) sitemap(w http.ResponseWriter, r *http.Request) {
	site, err := h.site(r)
	if err != nil {
		h.failed(w, r, err)
		return
	}
	pages, err := h.Pages.AllLivePages(r.Context())
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	entries := make([]seo.SitemapEntry, 0, len(pages))
	for _, p := range pages {
		if url := page.RelativeURL(site.RootPath, p.Path); url != "" && page.HasTemplate(p.ContentType) {
			entries = append(entries, seo.SitemapEntry{URLPath: strings.TrimPrefix(url, "/"), LastMod: p.UpdatedAt, NoIndex: p.NoIndex})
		}
	}
	xml, err := seo.SitemapXML(seo.SitemapFromPages(origin(r, site), entries))
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	writeBody(w, http.StatusOK, "application/xml; charset=utf-8", xml)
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
