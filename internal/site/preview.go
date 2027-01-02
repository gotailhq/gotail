package site

import (
	"context"
	"errors"
	"net/http"

	"gotail.org/core/page"
	"gotail.org/core/streamfield"
)

// PreviewHeaders are for an answer that shows what is not public yet. Whoever has its address
// can see it, so nothing may keep it, list it or pass the address on.
func PreviewHeaders(h http.Header) {
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "strict-origin") // also for the site's own pages, and what counts their visitors
	if h.Get("X-Frame-Options") != "" {
		h.Set("X-Frame-Options", "SAMEORIGIN") // the admin shows it beside the form
	}
}

// MarkPreviews is also for the routes of the project: one may show a preview, or answer a
// front end that does.
func MarkPreviews(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := page.PreviewAsked(r.URL); ok {
			PreviewHeaders(w.Header())
		}
		next.ServeHTTP(w, r)
	})
}

// previewWriter puts these headers on whatever a page answers, and stops a redirect, which
// would leave the preview.
type previewWriter struct {
	http.ResponseWriter
	started bool
	leadsTo string
}

func (w *previewWriter) WriteHeader(status int) {
	if w.started {
		return
	}
	w.started = status >= 200 // 103 only comes before the real one
	if to := w.Header().Get("Location"); to != "" && status/100 == 3 {
		w.leadsTo = to
		return
	}
	PreviewHeaders(w.Header())
	w.ResponseWriter.WriteHeader(status)
}

func (w *previewWriter) Flush() {
	w.WriteHeader(http.StatusOK)
	if w.leadsTo == "" {
		_ = http.NewResponseController(w.ResponseWriter).Flush()
	}
}

func (w *previewWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.leadsTo != "" {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (w *previewWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// previewNote is what the shipped page for a preview without a page says.
type previewNote struct {
	Title, Text    string
	Link, LinkText string
}

// servePreview answers a link to a preview, unless the page has no template.
func (h *Handler) servePreview(w http.ResponseWriter, r *http.Request, contentType, token string) (answered bool) {
	r = r.WithContext(page.InPreview(r.Context(), nil))
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		h.writeNote(w, http.StatusMethodNotAllowed, previewNote{
			Title: "Nothing was sent",
			Text:  "This is only a preview. The form works once the page is online.",
		})
		return true
	}
	p, err := h.Pages.GetPreview(context.WithoutCancel(r.Context()), contentType, token)
	if errors.Is(err, page.ErrNotFound) {
		note := previewNote{
			Title: "This preview has ended",
			Text:  "A link like this works for a day after the last edit, or until the page is published.",
		}
		if h.isOnline(r) {
			note.Link, note.LinkText = r.URL.EscapedPath(), "Go to the page that is online"
		}
		h.writeNote(w, http.StatusNotFound, note)
		return true
	}
	shown := &previewWriter{ResponseWriter: w}
	if err != nil {
		h.serverError(shown, r, err)
		return true
	}
	if !page.HasPublicTemplate(p) {
		return false
	}
	base := p.GetBasePage()
	site := base.Site()
	if site.RootPath == "" { // the page is outside every site
		site, _ = h.site(r)
	}
	visit := h.visit(r, site)
	on := visit.In(page.InPreview(page.Showing(context.Background(), base.ID), p))
	streamfield.Bind(on, p)
	h.writeAnswer(shown, r, "", nil, p, visit, on, visit.Answer(p, http.MethodGet))
	shown.WriteHeader(http.StatusOK) // a handler may have written nothing
	if shown.leadsTo != "" {
		w.Header().Del("Location")
		w.Header().Del("Content-Length")
		h.writeNote(w, http.StatusOK, previewNote{
			Title: "This page leads on",
			Text:  "Visitors go straight to another address.",
			Link:  shown.leadsTo, LinkText: shown.leadsTo,
		})
	}
	return true
}

// isOnline reports whether visitors find a page at the path of a preview. With several sites
// it could be the page of another one: a preview is where its editor is signed in.
func (h *Handler) isOnline(r *http.Request) bool {
	var sites int64
	if err := h.DB.WithContext(r.Context()).Model(&page.Site{}).Count(&sites).Error; err != nil || sites != 1 {
		return false
	}
	site, err := h.site(r)
	if err != nil {
		return false
	}
	base, err := h.Pages.GetPageByPath(r.Context(), site.RootPath.PathForURL(r.URL.Path))
	return err == nil && base.Live && page.HasTemplate(base.ContentType)
}

func (h *Handler) writeNote(w http.ResponseWriter, status int, note previewNote) {
	PreviewHeaders(w.Header())
	h.writeShipped(w, status, "preview.html", note)
}
