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

// Error pages.
//
// A 404 has no page behind it: the request resolved to nothing, so there is no
// TemplatePath to follow and nothing to execute a template with. Every project
// gets a styled page anyway — this package ships one of each, embedded in the
// binary and inline (no stylesheet, no /static, no network) — and a project
// replaces it by writing the file the framework looks for, templates/404.html or
// templates/500.html. Putting the file there is the whole configuration: there
// is nothing to declare, and a project that writes none keeps the shipped page.
//
// So the order is: the project's file if it is there, the page goTail ships
// otherwise. A project's template that is broken falls back to the shipped one
// rather than to a half-written response.
//
// The status code is not the template's to decide: the page is rendered into a
// buffer and written with the code underneath it, so no error page can turn a
// 404 into a 200.

// ErrorData is what an error template is executed with: the status and where the
// visitor was. It is deliberately not a page — there is no page — but field names
// line up with the page data where it makes sense (Title, SiteName), so one
// shared layout can render both.
type ErrorData struct {
	// Status is 404 or 500; StatusText is its standard wording.
	Status     int
	StatusText string
	// Title is "404 Not Found" — what a template puts in <title> or its heading.
	Title string
	// Path is the URL path that was asked for, so the page can say what it could
	// not find.
	Path string
	// SiteName is the site the request resolved to, when it resolved to one.
	SiteName string
}

// Conventional paths for the two error templates: a project that writes one
// here replaces the shipped page. There is no configuration to forget or to keep
// in sync with the file.
const (
	notFoundTemplatePath    = "templates/404.html"
	serverErrorTemplatePath = "templates/500.html"
)

// The pages goTail ships, one per status, embedded so every binary has them.
//
//go:embed templates/404.html templates/500.html
var shippedPages embed.FS

// shippedErrorTemplate parses the built-in page for a status, once per process:
// the bytes cannot change while it runs.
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

// WithLogger gives the handler somewhere to report a failure it cannot show: a
// 500 whose template could not be rendered, a page template that does not parse.
// Without one it logs to the standard logger.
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

// notFound answers 404 with the project's error page, or with the plain line.
func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.renderError(w, r, http.StatusNotFound)
}

// serverError answers 500 the same way, and reports the cause: a server error is
// the one response whose reason is invisible to whoever received it, so the log
// is the only place it can be read.
func (h *Handler) serverError(w http.ResponseWriter, r *http.Request, cause error) {
	if cause != nil {
		h.log().Error("gotail: site: server error", "method", r.Method, "path", r.URL.Path, "error", cause)
	} else {
		h.log().Error("gotail: site: server error", "method", r.Method, "path", r.URL.Path)
	}
	h.renderError(w, r, http.StatusInternalServerError)
}

// renderError writes status with the project's error page for it: the file it
// wrote at the conventional path, or the page goTail ships. The template is
// rendered into a buffer first: an error page that fails half-way through would
// otherwise leave a partial page under a status nobody can correct, and the
// whole point of this path is that it cannot make a bad response worse. The
// plain line is the last resort, and should never be reached — it is here so
// that a future mistake in this package degrades instead of blanking.
func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	body, err := h.errorBody(r, status)
	if err != nil {
		h.log().Error("gotail: site: error page", "status", status, "error", err)
		writeBody(w, status, "text/plain; charset=utf-8", []byte(plainError(status)))
		return
	}
	writeBody(w, status, "text/html; charset=utf-8", body)
}

// errorBody renders the error page for a status: the project's own file when it
// has written one and it works, the shipped page otherwise.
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
			// A template the project wrote that cannot be read is worth saying
			// out loud, even though the shipped page covers for it.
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
		// The project's page is broken; the visitor got the shipped one, which
		// is the right outcome and a thing the project needs to know.
		h.log().Error("gotail: site: falling back to the built-in error page", "status", status, "error", errors.Join(failures...))
	}
	return body.Bytes(), nil
}

// errorTemplatePath is the project's file for a status: the conventional path,
// when the project has written one. An absent file is not an error — the shipped
// page answers — so this is a lookup, not a check the caller has to handle. It
// is made per request rather than remembered, so dropping the file in place
// takes effect without a restart, which costs one stat per 404: nothing next to
// the queries that produced the 404.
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

// errorData collects what the template can say about the request: the status,
// the path, and the site the host resolved to (a 404 for a hostname serving
// nothing has no site to describe).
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
	// The name came with the cached resolution, so a 404 costs no query for it.
	data.SiteName = root.name
	return data
}

// plainError is one line of text, used only if the shipped page itself cannot be
// rendered: something to send instead of nothing.
func plainError(status int) string {
	return strconv.Itoa(status) + " " + http.StatusText(status) + "\n"
}
