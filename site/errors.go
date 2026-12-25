package site

import (
	"bytes"
	"cmp"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"sync"

	"gotail.org/core/page"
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

// A project replaces a shipped error page by writing its own at one of these paths.
const (
	notFoundTemplatePath    = "templates/404.html"
	serverErrorTemplatePath = "templates/500.html"
)

//go:embed templates/404.html templates/500.html templates/preview.html
var shippedPages embed.FS

// shippedErrorTemplate is the shipped page for a status.
func shippedErrorTemplate(status int) (*template.Template, error) {
	if status == http.StatusInternalServerError {
		return shippedTemplate("templates/500.html")
	}
	return shippedTemplate("templates/404.html")
}

// shippedTemplate parses one of the shipped pages, once per process.
func shippedTemplate(name string) (*template.Template, error) {
	if cached, ok := shippedTemplates.Load(name); ok {
		return cached.(*template.Template), nil
	}
	b, err := shippedPages.ReadFile(name)
	if err != nil {
		return nil, err
	}
	t, err := template.New("gotail:" + name).Parse(string(b))
	if err != nil {
		return nil, err
	}
	shippedTemplates.Store(name, t)
	return t, nil
}

var shippedTemplates sync.Map // name -> *template.Template

// WithLogger sets the logger for failures that a visitor is not told about.
func (h *Handler) WithLogger(logger *slog.Logger) *Handler {
	if logger != nil {
		h.logger = logger
	}
	return h
}

func (h *Handler) log() *slog.Logger {
	if h.logger != nil {
		return h.logger
	}
	return slog.Default()
}

func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.renderError(w, r, http.StatusNotFound)
}

// serverError answers 500 and logs the cause, which the visitor is not shown.
func (h *Handler) serverError(w http.ResponseWriter, r *http.Request, cause error) {
	if r.Context().Err() != nil {
		return // the visitor has left
	}
	if cause != nil {
		h.log().Error("gotail: site: server error", "method", r.Method, "path", r.URL.Path, "error", cause)
	} else {
		h.log().Error("gotail: site: server error", "method", r.Method, "path", r.URL.Path)
	}
	h.renderError(w, r, http.StatusInternalServerError)
}

// renderError writes the error page for status. It is rendered in full first, so a broken
// template cannot leave half a page.
func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	body, err := h.errorBody(r, status)
	if err != nil {
		h.log().Error("gotail: site: error page", "status", status, "error", err)
		writeBody(w, status, "text/plain; charset=utf-8", []byte(plainError(status)))
		return
	}
	writeBody(w, status, "text/html; charset=utf-8", body)
}

// errorBody renders the project's error page, or the shipped one if that fails.
func (h *Handler) errorBody(r *http.Request, status int) ([]byte, error) {
	var failures []error
	if path := h.errorTemplatePath(status); path != "" {
		tmpl, err := h.pageTemplate(path)
		if err == nil {
			var body []byte
			if body, err = tmpl.render(h.errorData(r, status)); err == nil {
				return body, nil
			}
		}
		failures = append(failures, fmt.Errorf("%s: %w", path, err))
	}
	t, err := shippedErrorTemplate(status)
	if err != nil {
		failures = append(failures, err)
		return nil, errors.Join(failures...)
	}
	var body bytes.Buffer
	if err := t.Execute(&body, h.errorData(r, status)); err != nil {
		failures = append(failures, err)
		return nil, errors.Join(failures...)
	}
	if len(failures) > 0 {
		h.log().Error("gotail: site: falling back to the built-in error page", "status", status, "error", errors.Join(failures...))
	}
	return body.Bytes(), nil
}

// errorTemplatePath returns the project's error page for status, or "" without one. It is
// looked up per request, so a new file works without a restart.
func (h *Handler) errorTemplatePath(status int) string {
	path := notFoundTemplatePath
	if status == http.StatusInternalServerError {
		path = serverErrorTemplatePath
	}
	if h.modTime(path).IsZero() {
		return ""
	}
	return path
}

func (h *Handler) errorData(r *http.Request, status int) ErrorData {
	data := ErrorData{Status: status, StatusText: http.StatusText(status), Path: r.URL.Path}
	data.Title, data.NoIndex = strconv.Itoa(status)+" "+data.StatusText, true
	if site, err := h.pages.SiteForHost(r.Context(), r.Host); err == nil {
		data.SiteName = site.SiteName
		data.BasePage.Path = cmp.Or(site.RootPath.PathForURL(r.URL.Path), site.RootPath.ChildPath(strconv.Itoa(status)))
	}
	return data
}

// plainError is the response when even the shipped page cannot be rendered.
func plainError(status int) string {
	return strconv.Itoa(status) + " " + http.StatusText(status) + "\n"
}
