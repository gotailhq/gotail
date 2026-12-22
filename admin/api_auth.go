package admin

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// apiLogin checks the credentials and sets the session cookie. A failed sign-in has no
// session to attribute it to, so the attempted email is recorded instead.
func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	skipped(r) // recorded below
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		// Remember asks for a long session and a cookie that outlives the browser.
		Remember string `json:"remember"`
	}
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	email := auth.NormalizeEmail(in.Email)
	// Checked before the password, so that a refused attempt costs no bcrypt check.
	if limiter := s.loginLimiter(); limiter != nil {
		if wait, blocked := limiter.blocked(email); blocked {
			s.recordRateLimitedLogin(w, r, email, wait)
			apiError(w, http.StatusTooManyRequests,
				"Too many failed sign-in attempts. Try again in "+waitText(wait)+".")
			return
		}
	}
	user, err := auth.Authenticate(s.db, in.Email, in.Password)
	if err != nil {
		s.recordFailedLogin(w, r, email, err)
		if limiter := s.loginLimiter(); limiter != nil {
			limiter.failed(email)
		}
		apiError(w, http.StatusUnauthorized, "Invalid credentials or inactive account.")
		return
	}
	if limiter := s.loginLimiter(); limiter != nil {
		limiter.succeeded(email)
	}
	// Groups are enforced from memory: this covers an account created since startup.
	s.applyRole(user)
	remember := in.Remember == "1" || in.Remember == "true"
	var token string
	if remember {
		token, err = s.sessions.CreateRemembered(user.ID, user.Email, user.IsSuperuser)
	} else {
		token, err = s.sessions.Create(user.ID, user.Email, user.IsSuperuser)
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "session error")
		return
	}
	if remember {
		auth.SetSessionCookie(w, token, auth.RememberedSessionTTL, s.secureCookies)
	} else {
		auth.SetSessionCookie(w, token, 0, s.secureCookies)
	}
	s.record(r, audit.Entry{
		UserID:     userIDPtr(user.ID),
		Action:     audit.ActionLogin,
		ObjectType: "user",
		ObjectID:   userIDPtr(user.ID),
		Status:     http.StatusOK,
		Details:    jsonDetails("Signed in", ""),
	})
	writeJSON(w, http.StatusOK, H{"user": H{
		"id":           user.ID,
		"email":        user.Email,
		"is_superuser": user.IsSuperuser,
	}})
}

// recordFailedLogin logs the email that was tried and why it failed, never the password.
func (s *Server) recordFailedLogin(w http.ResponseWriter, r *http.Request, email string, cause error) {
	reason := "wrong email or password"
	if errors.Is(cause, auth.ErrInactiveUser) {
		reason = "account is inactive"
	}
	s.record(r, audit.Entry{
		Action:     audit.ActionLoginFailed,
		ObjectType: "user",
		Status:     http.StatusUnauthorized,
		Details:    jsonDetails("Failed sign-in for "+email, `{"email":`+strconv.Quote(email)+`,"reason":`+strconv.Quote(reason)+`}`),
	})
}

// recordRateLimitedLogin logs an attempt refused before its password was checked.
func (s *Server) recordRateLimitedLogin(w http.ResponseWriter, r *http.Request, email string, wait time.Duration) {
	s.record(r, audit.Entry{
		Action:     audit.ActionLoginFailed,
		ObjectType: "user",
		Status:     http.StatusTooManyRequests,
		Details: jsonDetails("Throttled sign-in for "+email,
			`{"email":`+strconv.Quote(email)+`,"reason":"too many failed attempts","retry_after_seconds":`+
				strconv.Itoa(retryAfterSeconds(wait))+`}`),
	})
}

// waitText words a wait for the error message: "8 seconds", "2 minutes".
func waitText(d time.Duration) string {
	if secs := retryAfterSeconds(d); secs < 60 {
		return strconv.Itoa(secs) + " seconds"
	}
	mins := (retryAfterSeconds(d) + 59) / 60
	if mins == 1 {
		return "1 minute"
	}
	return strconv.Itoa(mins) + " minutes"
}

// apiLogout ends the session and clears the cookie.
func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	skipped(r)
	if sess := currentSession(r); sess != nil {
		id := sess.UserID
		s.record(r, audit.Entry{
			UserID:     &id,
			Action:     audit.ActionLogout,
			ObjectType: "user",
			ObjectID:   &id,
			Status:     http.StatusNoContent,
			Details:    jsonDetails("Signed out", ""),
		})
	}
	token, _ := r.Cookie(auth.SessionCookieName)
	if token != nil {
		s.sessions.Destroy(token.Value)
	}
	auth.ClearSessionCookie(w, s.secureCookies)
	w.WriteHeader(http.StatusNoContent)
}

// apiMe returns the signed-in account, the permissions it holds and the site name.
func (s *Server) apiMe(w http.ResponseWriter, r *http.Request) {
	sess := currentSession(r)
	if sess == nil {
		apiError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	account := s.accountOf(sess.UserID)
	writeJSON(w, http.StatusOK, H{
		"user": H{
			"id":           sess.UserID,
			"email":        sess.Email,
			"is_superuser": sess.Superuser,
			"role":         account.Role,
			"first_name":   account.FirstName,
			"last_name":    account.LastName,
			"permissions":  s.currentPermissions(sess),
		},
		"site_name": s.siteName,
	})
}

// accountOf returns the parts of the account that the session does not carry.
func (s *Server) accountOf(userID uint) *auth.User {
	u := auth.NewUser() // allocated from the registered model, not a hardcoded one
	if err := s.db.Select("role", "first_name", "last_name").First(u, userID).Error; err != nil {
		return &auth.User{}
	}
	return u.Base()
}

// currentPermissions lists the permissions the session holds.
func (s *Server) currentPermissions(sess *auth.Session) []string {
	known := rbac.AllPermissions()
	if sess.Superuser {
		return rbac.Keys(known)
	}
	key := rbac.UserKey(sess.UserID)
	out := make([]string, 0, len(known))
	for _, p := range known {
		if s.enforcer.HasPerm(key, p) {
			out = append(out, p.Key())
		}
	}
	return out
}
