package admin

import (
	"errors"
	"net/http"
	"runtime"
	"strings"
	"syscall"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/internal/refusal"
	"gotail.org/internal/trash"
)

// apiError writes a JSON error response: {"error": "..."}.
func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, H{"error": msg})
}

// apiFieldError is apiError naming the fields at fault, so the editor can open their tab.
func apiFieldError(w http.ResponseWriter, status int, message string, fields ...string) {
	writeJSON(w, status, H{"error": message, "fields": fields})
}

const (
	serverFailure = "Something went wrong on the server. Its log has the details."
	noDatabase    = "The database does not answer. Try again in a moment."
	diskFull      = "The server is out of disk space. Free some up"
)

// failure is what to say about err when nobody here is to blame: there is no room on the disk of the database or of the pictures,
// the database is busy with something long, or anything else.
func failure(r *http.Request, err error) (status int, text string) {
	full := syscall.ENOSPC
	if runtime.GOOS == "windows" {
		full = 112 // Go knows this one only by its number
	}
	var refused interface{ SQLState() string }
	var state string
	if errors.As(err, &refused) {
		state = refused.SQLState()
	}
	switch {
	case errors.Is(err, full), state == "53100", strings.Contains(err.Error(), "database or disk is full"):
		if trash.On() {
			return http.StatusInternalServerError, diskFull + ", for example by emptying the trash bin."
		}
		return http.StatusInternalServerError, diskFull + ", and try again."
	case strings.HasPrefix(state, "57P"), strings.Contains(err.Error(), "SQLITE_BUSY"): // PostgreSQL is shut down, or SQLite is locked
		if st := auditStateOf(r); st != nil {
			st.recorded = true // the entry would have to wait as well
		}
		return http.StatusServiceUnavailable, noDatabase
	}
	return http.StatusInternalServerError, serverFailure
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, doing string, err error) {
	s.logFailure(r, doing, err)
	status, text := failure(r, err)
	apiError(w, status, text)
}

// noSession answers when a session has ended, or cannot be read.
func (s *Server) noSession(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrNoSession) {
		apiError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	s.unavailable(w, r, err)
}

func (s *Server) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	s.logFailure(r, "checking the account", err)
	_, text := failure(r, err)
	if text == serverFailure {
		text = noDatabase
	}
	apiError(w, http.StatusServiceUnavailable, text)
}

func (s *Server) saveError(w http.ResponseWriter, r *http.Request, err error) {
	status, text, fields := s.explain(r, "saving", err)
	if len(fields) > 0 {
		apiFieldError(w, status, text, fields...)
		return
	}
	apiError(w, status, text)
}

func (s *Server) loadError(w http.ResponseWriter, r *http.Request, err error, what string) {
	if notFound(err) {
		apiError(w, http.StatusNotFound, "This "+what+" no longer exists.")
		return
	}
	s.fail(w, r, "loading "+what, err)
}

// explain returns what to tell an editor about err, and the form fields to blame, if any. An
// error that was not written for editors is logged.
func (s *Server) explain(r *http.Request, doing string, err error) (status int, text string, fields []string) {
	if status, text, fields = reasonOf(err); status > 0 {
		return status, text, fields
	}
	s.logFailure(r, doing, err)
	if status, text = s.refusedByDatabase(r.Method, err); status > 0 {
		return status, text, nil
	}
	status, text = failure(r, err)
	return status, text, nil
}

// reasonOf is what an error says to editors, or 0 when it was not written for them.
func reasonOf(err error) (status int, text string, fields []string) {
	var ofHook *hooks.Refusal
	var refused *refusal.Error
	switch {
	case errors.As(err, &ofHook):
		return http.StatusUnprocessableEntity, ofHook.Error(), nil
	case errors.As(err, &refused) && refused.Taken:
		return http.StatusConflict, refused.Error(), refused.Fields
	case errors.As(err, &refused):
		return http.StatusBadRequest, refused.Error(), refused.Fields
	case errors.Is(err, auth.ErrNoSession):
		return http.StatusUnauthorized, "authentication required", nil
	case errors.Is(err, errOutdated):
		return http.StatusPreconditionFailed, "This has changed since you opened it. Please look at it again.", nil
	case errors.Is(err, page.ErrUnknownType):
		return http.StatusBadRequest, "The project no longer has the type of this page. It can only be moved or deleted.", nil
	case notFound(err):
		return http.StatusNotFound, "This no longer exists: it may have been deleted in the meantime.", nil
	}
	return 0, "", nil
}

func (s *Server) refusedByDatabase(method string, err error) (status int, text string) {
	translator, ok := s.DB.Dialector.(gorm.ErrorTranslator)
	for ; ok && err != nil; err = errors.Unwrap(err) {
		known := translator.Translate(err)
		isUsed := errors.Is(known, gorm.ErrForeignKeyViolated) || strings.Contains(err.Error(), "FOREIGN KEY constraint failed") // SQLite has another number for ON DELETE RESTRICT
		var state interface{ SQLState() string }
		switch {
		case errors.Is(known, gorm.ErrDuplicatedKey):
			return http.StatusConflict, "One of these values is already taken."
		case isUsed && method == http.MethodDelete:
			return http.StatusConflict, "Something else still uses this, so it cannot be deleted."
		case isUsed:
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
		s.Logger.ErrorContext(r.Context(), "gotail admin: "+doing, "method", r.Method, "path", r.URL.Path, "error", err)
	}
}
