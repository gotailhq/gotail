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

// apiLogin authenticates with JSON credentials and sets the session cookie.
// Sign-in and failed sign-in are recorded here rather than by the audit
// middleware: a failure has no session to attribute the attempt to, which is
// exactly the case the log exists for, so the attempted email is kept instead.
func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	skipped(r) // recorded below; the middleware must not write a second row
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		// Remember is the "remember me" box, in the admin's checkbox convention
		// (the SPA sends "1" when it is ticked and "" when it is not): the
		// session gets the long lifetime and a persistent cookie, so closing the
		// browser does not sign the visitor out.
		Remember string `json:"remember"`
	}
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	email := auth.NormalizeEmail(in.Email)
	// A throttle is checked before the password is: the point of a delay is to
	// not spend bcrypt on an attempt that is going to be refused anyway. It is
	// keyed on the account, never on where the request says it came from.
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
	// The role is enforced from memory, so re-apply the stored one on sign-in:
	// that covers accounts created before the role existed as well as projects
	// that create their first users after the admin server was built.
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
	// The cookie's life follows the session's: persistent when the visitor asked
	// to be remembered, a browser-session cookie when they did not. Secure follows
	// the deployment: an HTTPS site gets a cookie a browser will not send in the
	// clear.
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

// recordFailedLogin logs an attempt that did not get in: the email that was
// tried, the address it came from, and why it failed. The password is never
// part of it — not even hashed.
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

// recordRateLimitedLogin logs an attempt that was refused before its password
// was checked. It is recorded as a failed sign-in, like any other attempt that
// did not get in, and says in the reason that it was the throttle rather than
// the password that stopped it — a run of these on one address is exactly the
// pattern worth seeing in the log, and it is the only trace of an attack that
// never reached the password check.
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

// waitText says how long a throttled client has to wait, in the units a person
// reads: "8 seconds", "2 minutes". The admin shows it in an error message.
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

// apiLogout ends the session and clears the cookie. The sign-out is recorded
// before the session goes, because afterwards there is nobody to attribute it
// to.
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

// apiMe returns the current user and the site name for the SPA chrome, plus
// the permissions the account holds (its group's matrix, or every permission
// for a superuser) so the admin can hide the sections it is not allowed to
// open instead of failing them one by one.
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

// accountOf returns the stored account, for the parts of it the session does not
// carry: the group that decides its permissions, and the name the chrome shows
// in place of an address.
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
