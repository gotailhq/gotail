package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"gotail.org/core/media"
	"gotail.org/internal/logs"
	"gotail.org/internal/lookup"
)

// H is a JSON object, the shape the API answers with.
type H = map[string]any

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent, so this can only be logged.
		logs.Default().Error("gotail admin: encoding JSON response: " + err.Error())
	}
}

// readJSON reads a JSON request body into v, or answers with an error. The Content-Type has
// to be JSON, which a cross-site page cannot send without a CORS preflight. After the body
// has arrived the caller's session and permissions are checked again (see recheckRequest).
func (s *Server) readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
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
	if err != nil {
		return false
	}
	return s.recheckRequest(w, r)
}

// withoutNUL drops NUL, which PostgreSQL cannot store, from a JSON text but keeps "\\u0000".
var withoutNUL = strings.NewReplacer(`\\`, `\\`, `\u0000`, "")

func isJSONContentType(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	return err == nil && mediaType == "application/json"
}

// inMemory is how much of an upload stays in the memory while it arrives. The rest goes to the folder for temporary files, unless the
// computer has none, and removeFiles deletes it. Go would keep 32 MB, in a buffer that doubles.
var inMemory = sync.OnceValue(func() int64 {
	try, err := os.CreateTemp("", "gotail-")
	if err != nil {
		return 32 << 20
	}
	_ = try.Close()
	_ = os.Remove(try.Name())
	return 1 << 20
})

// uploadedFile opens the file of a multipart upload, or answers with an error. The file's name
// is the title, unless the form has one.
func (s *Server) uploadedFile(w http.ResponseWriter, r *http.Request) (file multipart.File, title, name string, ok bool) {
	if limit := s.Media.MaxUploadSize(); limit > 0 {
		const framing = 1 << 20 // what a form has around the file
		r.Body = http.MaxBytesReader(w, r.Body, limit+framing)
	}
	var header *multipart.FileHeader
	err := r.ParseMultipartForm(inMemory())
	if err == nil {
		file, header, err = r.FormFile("file")
	}
	var tooLarge *http.MaxBytesError
	var noRoom *fs.PathError // in the folder for temporary files
	switch {
	case errors.As(err, &noRoom):
		s.fail(w, r, "receiving a file", err)
		return nil, "", "", false
	case errors.As(err, &tooLarge):
		limit := tooLarge.Limit
		if own := s.Media.MaxUploadSize(); own > 0 {
			limit = min(limit, own) // without what the form may add
		}
		apiError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(limit))
		return nil, "", "", false
	case err != nil:
		apiError(w, http.StatusBadRequest, "No file uploaded.")
		return nil, "", "", false
	}
	if !s.recheckRequest(w, r) {
		_ = file.Close()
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

// parseID reads the id of a row, or returns 0. SQLite would store one of 64 bits as a
// fraction, and then fail to read the whole table.
func parseID(text string) uint {
	n, err := strconv.ParseUint(strings.TrimSpace(text), 10, lookup.IDBits)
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

// load finds the object of a route with {id}, or answers with an error. name is for the audit log.
func load[T any](s *Server, w http.ResponseWriter, r *http.Request, what string, find func(context.Context, uint) (T, error), name func(T) string) (found T, ok bool) {
	id, ok := routeID(w, r, what)
	if !ok {
		return found, false
	}
	found, err := find(r.Context(), id)
	if err != nil {
		s.goneError(w, r, err, what, what, id)
		return found, false
	}
	auditObject(r, what, id, name(found))
	return found, true
}

// idValue is the value of a field for something that is chosen by its id, or "" for none.
// optionalID reads it.
func idValue(id *uint) string {
	if id == nil || *id == 0 {
		return ""
	}
	return fmt.Sprint(*id)
}

func optionalID(value string) *uint {
	if id := parseID(value); id != 0 {
		return &id
	}
	return nil
}

func fmtTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}
