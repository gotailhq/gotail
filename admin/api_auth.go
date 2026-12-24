package admin

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/internal/lookup"
)

// apiLogin checks the credentials and sets the session cookie. A failed sign-in has no
// session to attribute it to, so the attempted email is recorded instead.
func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		// Remember asks for a long session and a cookie that outlives the browser.
		Remember string `json:"remember"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	email := auth.NormalizeEmail(in.Email)
	limiter, key := s.loginLimiter(), s.loginKey(r, email)
	if limiter != nil {
		if wait := limiter.Attempt(key); wait > 0 {
			s.recordRateLimitedLogin(w, r, email, wait)
			apiError(w, http.StatusTooManyRequests,
				"Too many failed sign-in attempts. Try again in "+waitText(wait)+".")
			return
		}
	}
	user, err := auth.Authenticate(s.db, in.Email, in.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrInactiveUser) {
		s.recordFailedLogin(w, r, email, err)
		apiError(w, http.StatusUnauthorized, "Invalid credentials or inactive account.")
		return
	}
	if limiter != nil {
		limiter.Succeeded(key)
	}
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	if limiter != nil {
		s.rememberDevice(w, r, email)
	}
	remember := ticked(in.Remember)
	token, err := s.sessions.Create(user.ID, remember)
	if err != nil {
		s.unavailable(w, r, err)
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
		Details:    audit.Details("Signed in", nil),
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
		Details:    audit.Details("Failed sign-in for "+email, map[string]any{"email": email, "reason": reason}),
	})
}

// recordRateLimitedLogin logs an attempt refused before its password was checked.
func (s *Server) recordRateLimitedLogin(w http.ResponseWriter, r *http.Request, email string, wait time.Duration) {
	s.record(r, audit.Entry{
		Action:     audit.ActionLoginFailed,
		ObjectType: "user",
		Status:     http.StatusTooManyRequests,
		Details: audit.Details("Throttled sign-in for "+email,
			map[string]any{"email": email, "reason": "too many failed attempts", "retry_after_seconds": retryAfterSeconds(wait)}),
	})
}

// waitText words a wait for the error message: "8 seconds", "2 minutes".
func waitText(d time.Duration) string {
	n, unit := retryAfterSeconds(d), "second"
	if n >= 60 {
		n, unit = (n+59)/60, "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return strconv.Itoa(n) + " " + unit
}

// apiLogout ends the session and clears the cookie.
func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	if sess := currentSession(r); sess != nil {
		id := sess.UserID
		s.record(r, audit.Entry{
			UserID:     &id,
			Action:     audit.ActionLogout,
			ObjectType: "user",
			ObjectID:   &id,
			Status:     http.StatusNoContent,
			Details:    audit.Details("Signed out", nil),
		})
	}
	token, _ := r.Cookie(auth.SessionCookieName)
	if token != nil {
		if err := s.sessions.Destroy(token.Value); err != nil {
			s.unavailable(w, r, err)
			return
		}
	}
	auth.ClearSessionCookie(w, s.secureCookies)
	w.WriteHeader(http.StatusNoContent)
}

// apiMe returns the signed-in account with its permissions, and what the admin needs of the site.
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
		"site_name":       s.siteName,
		"has_pages":       page.AnyPageType(),
		"max_upload_size": max(s.maxUploadSize, 0), // 0 means no limit
	})
}

// accountOf returns the parts of the account that the session does not carry.
func (s *Server) accountOf(userID uint) *auth.User {
	u := auth.NewUser() // allocated from the registered model, not a hardcoded one
	if err := lookup.First(s.db.Select("role", "first_name", "last_name"), u, userID); err != nil {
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
	out := make([]string, 0, len(known))
	for _, p := range known {
		if s.enforcer.HasPerm(sess.Role, p) {
			out = append(out, p.Key())
		}
	}
	return out
}
