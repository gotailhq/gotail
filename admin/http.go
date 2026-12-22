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

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
)

// H is a JSON object, the shape the API answers with.
type H = map[string]any

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent, so this can only be logged.
		slog.Error("gotail admin: encoding JSON response: " + err.Error())
	}
}

// apiError writes a JSON error response: {"error": "..."}.
func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, H{"error": msg})
}

// readJSON reads a JSON request body into v, or answers with an error. The Content-Type has
// to be JSON, which a cross-site page cannot send without a CORS preflight.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	limit := int64(16 << 20)
	if currentSession(r) == nil {
		limit = 64 << 10
	}
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		apiError(w, http.StatusBadRequest, "expected a JSON request body")
		return false
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		apiError(w, http.StatusRequestEntityTooLarge, "The request is too large. The limit is "+humanBytes(limit)+".")
	case err != nil:
		apiError(w, http.StatusBadRequest, "invalid JSON body")
	}
	return err == nil
}

func isJSONContentType(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}

// uploadRequestError answers a failed multipart read: 413 when the body is too large.
func uploadRequestError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(maxErr.Limit))
		return
	}
	apiError(w, http.StatusBadRequest, "No file uploaded.")
}

// uploadStoreError answers an upload the store refused: 413 when too large, else 400.
func uploadStoreError(w http.ResponseWriter, err error) {
	var tooLarge *media.TooLargeError
	if errors.As(err, &tooLarge) {
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(tooLarge.Limit))
		return
	}
	saveError(w, err, http.StatusBadRequest)
}

func tooLargeMessage(limit int64) string {
	return fmt.Sprintf("File is too large. The limit is %s.", humanBytes(limit))
}

// humanBytes renders a byte count, as megabytes when it is a whole number of them.
func humanBytes(n int64) string {
	const unit = 1 << 20
	if n >= unit && n%unit == 0 {
		return fmt.Sprintf("%d MB", n/unit)
	}
	return fmt.Sprintf("%d bytes", n)
}

// pathID reads a numeric path parameter.
func pathID(r *http.Request, name string) (uint, bool) {
	n, err := strconv.ParseUint(r.PathValue(name), 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return uint(n), true
}

// routeID is pathID for the {id} of an object, or answers with an error.
func routeID(w http.ResponseWriter, r *http.Request, what string) (uint, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid "+what+" id")
	}
	return id, ok
}

// loadError reports an object that could not be loaded.
func loadError(w http.ResponseWriter, err error, what string) {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, page.ErrNotFound) {
		apiError(w, http.StatusNotFound, what+" not found")
		return
	}
	apiError(w, http.StatusInternalServerError, "loading "+what+": "+err.Error())
}

type middleware = func(http.Handler) http.Handler

// requestCtxKey keys the values the admin keeps on a request context.
type requestCtxKey int

const auditStateKey requestCtxKey = iota

// statusWriter remembers the status a handler wrote, for the audit middleware.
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

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// clientIP is the address of the connection, for the audit log. X-Forwarded-For is not
// used, because a client could write any address there.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
