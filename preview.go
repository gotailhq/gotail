package gotail

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"gotail.org/core/page"
	"gotail.org/internal/site"
)

// previewAt reads PreviewURL: a whole address, or a path of the site. nil means none.
func (c Config) previewAt() (*url.URL, error) {
	if c.PreviewURL == "" {
		return nil, nil
	}
	at, err := url.Parse(c.PreviewURL)
	whole := err == nil && at.Host != "" && (at.Scheme == "http" || at.Scheme == "https")
	if !whole && (err != nil || at.Scheme != "" || at.Host != "" || !strings.HasPrefix(at.Path, "/")) {
		return nil, fmt.Errorf("gotail: Config.PreviewURL is %q; it has to be an address such as "+
			"https://example.com/preview, or a path such as /preview", c.PreviewURL)
	}
	return at, nil
}

// previewOf is Config.PreviewURL for a page. A path is one of the site that the page is on.
// Only a route in Mux is wherever the admin is.
func (a *App) previewOf(p *page.BasePage) *url.URL {
	if a.previewAt.Host != "" || a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return a.previewAt
	}
	origin := cmp.Or(p.Site().Origin, strings.TrimRight(a.cfg.BaseURL, "/"))
	at, err := url.Parse(origin + a.previewAt.String())
	if err != nil {
		return a.previewAt
	}
	return at
}

// previewOrigins are the addresses besides the admin's own that it shows previews from.
func (a *App) previewOrigins() []string {
	if a.previewAt == nil {
		return nil
	}
	if a.previewAt.Host != "" {
		return []string{a.cfg.PreviewURL}
	}
	if a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return nil
	}
	origins, err := a.pages.Origins(context.Background())
	if err != nil {
		a.logger.Error("gotail: reading the sites for previews", "error", err)
	}
	return append(origins, a.cfg.BaseURL)
}

func (a *App) hasPreviewRoute() bool {
	_, route := a.mux.Handler(&http.Request{Method: http.MethodGet, URL: a.previewAt})
	return route != "" && (route != "/" || !a.publicSite.Load())
}

// markPreviews is also for the routes of the project: one may show a preview, or answer a
// front end that does.
func markPreviews(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := page.PreviewAsked(r.URL); ok {
			site.PreviewHeaders(w.Header())
		}
		next.ServeHTTP(w, r)
	})
}
