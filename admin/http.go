package admin

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/refusal"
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

const serverFailure = "Something went wrong on the server. Its log has the details."

func (s *Server) fail(w http.ResponseWriter, r *http.Request, doing string, err error) {
	s.logFailure(r, doing, err)
	apiError(w, http.StatusInternalServerError, serverFailure)
}

func (s *Server) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	s.logFailure(r, "checking the account", err)
	apiError(w, http.StatusServiceUnavailable, "The database does not answer. Try again in a moment.")
}

func (s *Server) saveError(w http.ResponseWriter, r *http.Request, err error) {
	status, text, field := s.explain(r, "saving", err)
	if field != "" {
		apiFieldError(w, status, text, field)
		return
	}
	apiError(w, status, text)
}

// explain returns what to tell an editor about err, and the form field to blame, if any. An
// error that was not written for editors is logged.
func (s *Server) explain(r *http.Request, doing string, err error) (status int, text, field string) {
	var ofHook *hooks.Refusal
	var refused *refusal.Error
	switch {
	case errors.As(err, &ofHook):
		return http.StatusUnprocessableEntity, ofHook.Error(), ""
	case errors.As(err, &refused) && refused.Taken:
		return http.StatusConflict, refused.Error(), refused.Field
	case errors.As(err, &refused):
		return http.StatusBadRequest, refused.Error(), refused.Field
	case errors.Is(err, errOutdated):
		return http.StatusPreconditionFailed, "This has changed since you opened it. Please look at it again.", ""
	case errors.Is(err, page.ErrUnknownType):
		return http.StatusBadRequest, "The project no longer has the type of this page. It can only be moved or deleted.", ""
	case notFound(err):
		return http.StatusNotFound, "This no longer exists: it may have been deleted in the meantime.", ""
	}
	s.logFailure(r, doing, err)
	if status, text := s.refusedByDatabase(r, err); status > 0 {
		return status, text, ""
	}
	return http.StatusInternalServerError, serverFailure, ""
}

func (s *Server) refusedByDatabase(r *http.Request, err error) (status int, text string) {
	translator, ok := s.DB.Dialector.(gorm.ErrorTranslator)
	for ; ok && err != nil; err = errors.Unwrap(err) {
		known := translator.Translate(err)
		var state interface{ SQLState() string }
		switch {
		case errors.Is(known, gorm.ErrDuplicatedKey):
			return http.StatusConflict, "One of these values is already taken."
		case errors.Is(known, gorm.ErrForeignKeyViolated) && r.Method == http.MethodDelete:
			return http.StatusConflict, "Something else still uses this, so it cannot be deleted."
		case errors.Is(known, gorm.ErrForeignKeyViolated):
			return http.StatusConflict, "Something that was chosen here does not exist."
		case errors.Is(known, gorm.ErrCheckConstraintViolated), strings.Contains(err.Error(), "CHECK constraint failed"):
			return http.StatusBadRequest, "One of these values is not allowed."
		case errors.As(err, &state) && (strings.HasPrefix(state.SQLState(), "22") || state.SQLState() == "54000"):
			return http.StatusBadRequest, "One of these values does not fit its field."
		}
	}
	return 0, ""
}

func notFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, page.ErrNotFound)
}

func (s *Server) logFailure(r *http.Request, doing string, err error) {
	if r.Context().Err() == nil { // else the browser has left
		s.logf("%s %s: %s: %v", r.Method, r.URL.Path, doing, err)
	}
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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil {
		err = json.Unmarshal([]byte(withoutNUL.Replace(string(body))), v)
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		apiError(w, http.StatusRequestEntityTooLarge, "The request is too large. The limit is "+humanBytes(limit)+".")
	case err != nil:
		apiError(w, http.StatusBadRequest, "invalid JSON body")
	}
	return err == nil
}

// withoutNUL drops NUL, which PostgreSQL cannot store, from a JSON text but keeps "\\u0000".
var withoutNUL = strings.NewReplacer(`\\`, `\\`, `\u0000`, "")

// readable refuses an address that is not text, since PostgreSQL cannot search for it.
func readable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.QueryUnescape(r.URL.RawQuery)
		if text := r.URL.Path + query; err != nil || !utf8.ValidString(text) || strings.Contains(text, "\x00") {
			apiError(w, http.StatusBadRequest, "The address has characters that cannot be read.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isJSONContentType(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	return err == nil && mediaType == "application/json"
}

// uploadedFile opens the file of a multipart upload, or answers with an error. The file's name
// is the title, unless the form has one.
func (s *Server) uploadedFile(w http.ResponseWriter, r *http.Request) (file multipart.File, title, name string, ok bool) {
	if limit := s.Media.MaxUploadSize(); limit > 0 {
		const framing = 1 << 20 // what a form has around the file
		r.Body = http.MaxBytesReader(w, r.Body, limit+framing)
	}
	file, header, err := r.FormFile("file")
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(tooLarge.Limit))
		return nil, "", "", false
	case err != nil:
		apiError(w, http.StatusBadRequest, "No file uploaded.")
		return nil, "", "", false
	}
	return file, cmp.Or(strings.TrimSpace(r.PostFormValue("title")), header.Filename), header.Filename, true
}

// uploadStoreError answers an upload the store refused: 413 when too large, else 400.
func (s *Server) uploadStoreError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *media.TooLargeError
	if errors.As(err, &tooLarge) {
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(tooLarge.Limit))
		return
	}
	s.saveError(w, r, err)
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
	id := parseID(r.PathValue(name))
	return id, id != 0
}

// parseID reads the id of a row, or returns 0. SQLite would store one of more than 63 bits
// as a fraction, and then fail to read the whole table.
func parseID(text string) uint {
	n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 63)
	if err != nil {
		return 0
	}
	return uint(n)
}

// routeID is pathID for the {id} of an object, or answers with an error.
func routeID(w http.ResponseWriter, r *http.Request, what string) (uint, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid "+what+" id")
	}
	return id, ok
}

func (s *Server) loadError(w http.ResponseWriter, r *http.Request, err error, what string) {
	if notFound(err) {
		apiError(w, http.StatusNotFound, what+" not found")
		return
	}
	s.fail(w, r, "loading "+what, err)
}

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

// clientIP is where a request came from, for the audit log. Anybody can write an X-Forwarded-For,
// so it only counts from this computer and from a private network, such as Docker's, where a proxy
// may be, and there only the last address, which the proxy has added. Without a proxy, somebody
// in that network can still write what they like.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if near, err := netip.ParseAddr(host); err == nil && (near.IsLoopback() || near.IsPrivate()) {
		forwarded := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
		last := strings.TrimSpace(forwarded[strings.LastIndexByte(forwarded, ',')+1:])
		if visitor, err := netip.ParseAddr(last); err == nil {
			return visitor.Unmap().WithZone("").String()
		}
	}
	return host
}
