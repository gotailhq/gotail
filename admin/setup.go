package admin

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/gotailhq/gotail/core/auth"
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
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if !s.setupValid(in.Token) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if in.Email == "" || in.Password == "" {
		apiError(w, http.StatusBadRequest, "email and password are required")
		return
	}
	if _, err := auth.CreateSuperuser(s.db, in.Email, in.Password, in.FirstName, in.LastName); err != nil {
		apiError(w, http.StatusConflict, "could not create superuser")
		return
	}
	s.setupToken = "" // setup is one-shot
	w.WriteHeader(http.StatusNoContent)
}

// setupValid reports whether the token matches and no superuser exists yet.
func (s *Server) setupValid(token string) bool {
	if s.setupToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.setupToken)) != 1 {
		return false
	}
	n, err := auth.CountSuperusers(context.Background(), s.db)
	return err == nil && n == 0
}
