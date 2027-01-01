package admin

import (
	"context"
	"crypto/subtle"
	"net/http"

	"gotail.org/core/auth"
)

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
	if !s.readJSON(w, r, &in) {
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
		apiError(w, http.StatusBadRequest, auth.NoEmail)
		return
	}
	if problem := auth.PasswordProblem(in.Password); problem != "" {
		apiError(w, http.StatusBadRequest, problem)
		return
	}
	if _, err := auth.CreateSuperuser(s.DB, in.Email, in.Password, in.FirstName, in.LastName); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.setupToken = ""
	w.WriteHeader(http.StatusNoContent)
}

// apiSetupOpen tells the sign-in screen that there is nobody yet who could sign in.
func (s *Server) apiSetupOpen(w http.ResponseWriter, r *http.Request) {
	n, err := auth.CountSuperusers(r.Context(), s.DB)
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"open": n == 0})
}

// setupValid reports whether the token matches and no superuser exists yet.
func (s *Server) setupValid(token string) (bool, error) {
	if s.setupToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.setupToken)) != 1 {
		return false, nil
	}
	n, err := auth.CountSuperusers(context.Background(), s.DB)
	return n == 0, err
}
