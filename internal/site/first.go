package site

import (
	"context"
	"net/http"
	"path"
	"runtime/debug"
	"slices"
	"time"

	"gotail.org/core/page"
)

// Fresh tells BeFirst of a page that has just gone online.
func (h *Handler) Fresh(p *page.BasePage) {
	site := p.Site()
	url := page.RelativeURL(site.RootPath, p.Path)
	if url == "" {
		return // it belongs to no site
	}
	for _, one := range []string{url, path.Dir(url), "/"} { // the lists that show it are likely above it
		select {
		case h.fresh <- address{site.Hostname, one}:
		default: // too many at once, as in an import
		}
	}
}

type address struct{ host, path string }

// BeFirst visits the pages that have just gone online, and the lists that show them, until ctx ends. Otherwise the first visitor
// of a story waits until its pictures are made, which takes a second for three photos of a phone.
func (h *Handler) BeFirst(ctx context.Context) {
	for {
		var all []address
		select {
		case <-ctx.Done():
			return
		case one := <-h.fresh:
			all = append(all, one)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second): // somebody may publish several pages with one click
		}
		for len(h.fresh) > 0 {
			if one := <-h.fresh; !slices.Contains(all, one) {
				all = append(all, one)
			}
		}
		for _, one := range all {
			if ctx.Err() == nil {
				h.visitFirst(ctx, one)
			}
		}
	}
}

func (h *Handler) visitFirst(ctx context.Context, at address) {
	defer func() { // nobody else would catch a panic in a type of the project, because no server is around this
		if v := recover(); v != nil {
			h.Logger.Error("gotail: site: the first visit to a new page", "path", at.path, "error", v, "stack", string(debug.Stack()))
		}
	}()
	ctx = page.InPreview(ctx, nil) // it is no reader
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+at.host+at.path, nil)
	if err != nil {
		return
	}
	r.Header.Set("User-Agent", "GoTail")
	r.RequestURI, r.URL.Scheme, r.URL.Host = at.path, "", "" // as a server gets it
	h.ServePage(nobody{}, r)
}

// nobody takes the answer to a visit that only makes pictures.
type nobody http.Header

func (n nobody) Header() http.Header       { return http.Header(n) }
func (nobody) Write(b []byte) (int, error) { return len(b), nil }
func (nobody) WriteHeader(int)             {}
