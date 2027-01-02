package site

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"

	"gotail.org/core/page"
	"gotail.org/internal/httpstatus"
)

// ErrorData is what the error templates get. It has all that a page has, so that they can use
// the same base template; its title is "404 Not Found".
type ErrorData struct {
	page.BasePage
	Status     int // 404 or 500
	StatusText string
	Path       string // the address that was asked for
	SiteName   string
}

// shipped has the pages for a project without its own at the same path, such as templates/404.html.
var (
	//go:embed templates/404.html templates/500.html templates/preview.html
	shippedFiles embed.FS
	shipped      = template.Must(template.ParseFS(shippedFiles, "templates/*.html"))
)

func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.renderError(w, r, http.StatusNotFound)
}

// serverError answers 500 and logs the cause, which the visitor is not shown.
func (h *Handler) serverError(w http.ResponseWriter, r *http.Request, cause error) {
	if r.Context().Err() != nil {
		return // the visitor has left
	}
	h.Logger.ErrorContext(r.Context(), "gotail: site: server error", "method", r.Method, "path", r.URL.Path, "error", cause)
	httpstatus.Forget(w.Header())
	h.renderError(w, r, http.StatusInternalServerError)
}

// renderError writes the project's error page for status, or the shipped one if that fails. It
// is rendered in full first, so a broken template cannot leave half a page.
func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	data, visit := h.errorData(r, status)
	name := strconv.Itoa(status) + ".html"
	if path := "templates/" + name; !h.modTime(path).IsZero() {
		tmpl, err := h.pageTemplate(path)
		var body []byte
		if err == nil {
			body, err = tmpl.render(visit.In(context.Background()), data)
		}
		if err == nil {
			writePage(w, status, body, visit.Audience())
			return
		}
		h.Logger.Error("gotail: site: falling back to the built-in error page", "status", status, "error", fmt.Errorf("%s: %w", path, err))
	}
	h.writeShipped(w, status, name, data)
}

func (h *Handler) writeShipped(w http.ResponseWriter, status int, name string, data any) {
	var body bytes.Buffer
	if err := shipped.ExecuteTemplate(&body, name, data); err != nil {
		h.Logger.Error("gotail: site: a built-in page", "name", name, "error", err)
		http.Error(w, http.StatusText(status), status)
		return
	}
	writeBody(w, status, "text/html; charset=utf-8", body.Bytes())
}

func (h *Handler) errorData(r *http.Request, status int) (ErrorData, Visit) {
	data := ErrorData{Status: status, StatusText: http.StatusText(status), Path: r.URL.Path}
	data.Title, data.NoIndex = strconv.Itoa(status)+" "+data.StatusText, true
	site, err := h.Pages.SiteForHost(r.Context(), r.Host)
	if err == nil {
		data.SiteName = site.SiteName
		data.BasePage.Path = cmp.Or(site.RootPath.PathForURL(r.URL.Path), site.RootPath.ChildPath(strconv.Itoa(status)))
	}
	visit := h.visit(r, site)
	data.In(visit.In(context.Background()))
	return data, visit
}
