package admin

import (
	"context"
	"crypto/subtle"
	"net/http"
	"unicode/utf8"

	"github.com/gotailhq/gotail/core/auth"
)

const noEmail = "Enter an email address such as ada@example.com."

// apiSetup creates the first superuser. It needs the one-time token of SetSetupToken, and
// answers 404 once a superuser exists.
func (s *Server) apiSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token     string `json:"token"`
		Email     string `json:"email"`
		Password  string `json:"password"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	valid, err := s.setupValid(in.Token)
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	if !valid {
		apiError(w, http.StatusNotFound, "This setup link no longer works. Sign in if the first account exists, or use the newest link that the server printed.")
		return
	}
	if !auth.ValidEmail(auth.NormalizeEmail(in.Email)) {
		apiError(w, http.StatusBadRequest, noEmail)
		return
	}
	if problem := passwordProblem(in.Password); problem != "" {
		apiError(w, http.StatusBadRequest, problem)
		return
	}
	if _, err := auth.CreateSuperuser(s.db, in.Email, in.Password, in.FirstName, in.LastName); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.setupToken = ""
	w.WriteHeader(http.StatusNoContent)
}

// setupValid reports whether the token matches and no superuser exists yet.
func (s *Server) setupValid(token string) (bool, error) {
	if s.setupToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.setupToken)) != 1 {
		return false, nil
	}
	n, err := auth.CountSuperusers(context.Background(), s.db)
	return n == 0, err
}

// passwordProblem says why a password is refused, or "". bcrypt cannot take over 72 bytes.
func passwordProblem(password string) string {
	switch {
	case utf8.RuneCountInString(password) < 8:
		return "The password must have at least 8 characters."
	case len(password) > 72:
		return "The password is too long. Use at most 72 characters, or fewer with accents or emoji."
	}
	return ""
}
