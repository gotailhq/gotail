package site

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
)

// ErrorData is what the error templates are executed with.
type ErrorData struct {
	// Status is 404 or 500; StatusText is its standard wording.
	Status     int
	StatusText string
	// Title is the status and its wording, such as "404 Not Found".
	Title string
	// Path is the URL path that was asked for.
	Path string
	// SiteName is the site's name, or "" when there is none.
	SiteName string
}

// A project replaces a shipped error page by writing its own at one of these paths.
const (
	notFoundTemplatePath    = "templates/404.html"
	serverErrorTemplatePath = "templates/500.html"
)

// shippedPages holds the default error pages.
//
//go:embed templates/404.html templates/500.html
var shippedPages embed.FS

// shippedErrorTemplate parses the shipped page for a status, once per process.
func shippedErrorTemplate(status int) (*template.Template, error) {
	name := "templates/404.html"
	if status == http.StatusInternalServerError {
		name = "templates/500.html"
	}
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
		t, err := h.pageTemplate(path)
		if err == nil {
			var body bytes.Buffer
			if err := t.ExecuteTemplate(&body, pageTemplateName(path), h.errorData(r, status)); err == nil {
				return body.Bytes(), nil
			} else {
				failures = append(failures, fmt.Errorf("%s: %w", path, err))
			}
		} else {
			failures = append(failures, fmt.Errorf("%s: %w", path, err))
		}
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
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func (h *Handler) errorData(r *http.Request, status int) ErrorData {
	ctx := r.Context()
	data := ErrorData{
		Status:     status,
		StatusText: http.StatusText(status),
		Title:      strconv.Itoa(status) + " " + http.StatusText(status),
		Path:       r.URL.Path,
	}
	root, ok := h.siteRoot(ctx, r.Host)
	if !ok {
		return data
	}
	data.SiteName = root.name
	return data
}

// plainError is the response when even the shipped page cannot be rendered.
func plainError(status int) string {
	return strconv.Itoa(status) + " " + http.StatusText(status) + "\n"
}
