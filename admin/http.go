package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/media"
)

// Helpers shared by the admin's handlers: writing a JSON response, reading a
// path parameter, decoding a body, and the middleware type the routes are
// wrapped in.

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
//
// The Content-Type is required to be JSON. Decoding alone would accept a JSON
// body sent as text/plain, and text/plain is one of the three types a cross-site
// HTML form or fetch can send without a CORS preflight — so without this a
// hostile page could drive a write endpoint using the visitor's session, with the
// session cookie's SameSite=Lax as the only thing in the way. Requiring the type
// is what makes "these endpoints speak JSON" a defence rather than a convention.
func decodeJSON(r *http.Request, v any) error {
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		return errors.New("expected a JSON request body")
	}
	return json.NewDecoder(r.Body).Decode(v)
}

// isJSONContentType reports whether a Content-Type header names JSON, allowing for
// the charset parameter a client may add.
func isJSONContentType(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}

// uploadRequestError answers a multipart read that failed. An upload over the
// ceiling is reported as 413 rather than 400: the request was well formed and
// only too large, and a client needs to be able to tell those apart to say
// something useful. The cap is applied with http.MaxBytesReader, whose error
// surfaces here through FormFile.
func uploadRequestError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(maxErr.Limit))
		return
	}
	apiError(w, http.StatusBadRequest, "No file uploaded.")
}

// uploadStoreError answers a store that refused an upload: the size ceiling gets
// 413 with the limit spelled out, anything else keeps the store's own message
// under 400 (an image whose bytes are not an image, a document that is one).
func uploadStoreError(w http.ResponseWriter, err error) {
	var tooLarge *media.TooLargeError
	if errors.As(err, &tooLarge) {
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(tooLarge.Limit))
		return
	}
	apiError(w, http.StatusBadRequest, err.Error())
}

// tooLargeMessage is what a client is told when an upload is over the ceiling.
// The limit is the file limit, not the request cap, so the number a client reads
// is the one the project configured.
func tooLargeMessage(limit int64) string {
	return fmt.Sprintf("File is too large. The limit is %s.", humanBytes(limit))
}

// humanBytes renders a byte count for a message: whole megabytes when the number
// is one, bytes otherwise.
func humanBytes(n int64) string {
	const unit = 1 << 20
	if n >= unit && n%unit == 0 {
		return fmt.Sprintf("%d MB", n/unit)
	}
	return fmt.Sprintf("%d bytes", n)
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
