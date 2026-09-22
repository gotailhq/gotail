package admin

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// This file is the admin's plumbing on net/http: the handful of things every
// handler needs (write a JSON response, read a path parameter, decode a body),
// and the two small types that replace what the router used to provide — the
// middleware shape and a response writer that remembers its status.
//
// Handlers are plain http.HandlerFunc throughout: (w, r) in, JSON out. Nothing
// here is a framework, so a project can mount the admin (or its own routes)
// under whatever router it likes.

// H is a JSON object, the shape the API answers with.
type H = map[string]any

// writeJSON writes v as the response body with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status line is already out; all that is left is to say so.
		slog.Error("gotail admin: encoding JSON response: " + err.Error())
	}
}

// apiError writes a JSON error response: {"error": "..."}.
func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, H{"error": msg})
}

// decodeJSON reads a JSON request body into v.
func decodeJSON(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}

// pathID reads a numeric path parameter (written "{id}" in the route pattern).
func pathID(r *http.Request, name string) (uint, bool) {
	n, err := strconv.ParseUint(r.PathValue(name), 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return uint(n), true
}

// middleware wraps a handler — the standard library's shape, so the admin's own
// middleware and a project's compose with each other.
type middleware = func(http.Handler) http.Handler

// chain wraps h in the given middleware, outermost first.
func chain(h http.Handler, mw ...middleware) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}

// requestCtxKey names the values the admin carries on a request context (the
// standard library's answer to a per-request bag of state).
type requestCtxKey int

const auditStateKey requestCtxKey = iota

// statusWriter remembers the status a handler wrote, so the audit middleware can
// record the outcome of the request it wrapped.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying writer, so http.ResponseController (flushing,
// deadlines) keeps working through the wrapper.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// clientIP is the address a request came from, for the audit log. Proxy headers
// win: the admin is usually behind one.
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	if real := r.Header.Get("X-Real-IP"); real != "" {
		return strings.TrimSpace(real)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
