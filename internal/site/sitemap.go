package site

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/seo"
)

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
	urls := make([]seo.SitemapURL, 0, len(pages))
	for _, p := range pages {
		url := page.RelativeURL(site.RootPath, p.Path)
		if url == "" || !page.HasTemplate(p.ContentType) {
			continue
		}
		entry := seo.SitemapURL{Loc: strings.TrimRight(origin(r, site), "/") + url}
		if !p.UpdatedAt.IsZero() {
			entry.LastMod = p.UpdatedAt.UTC().Format(time.RFC3339)
		}
		urls = append(urls, entry)
	}
	xml, err := seo.SitemapXML(urls)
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
