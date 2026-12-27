package admin

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/lookup"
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
	if !s.readJSON(w, r, &in) {
		return
	}
	if s.SecureCookies && dropsSecureCookies(r) {
		apiError(w, http.StatusBadRequest, "Signing in needs HTTPS. Go to "+s.Pages.BaseURL()+"/admin/.")
		return
	}
	email := auth.NormalizeEmail(in.Email)
	limited, key := !s.DisableLoginRateLimit, s.loginKey(r, email)
	if limited {
		if wait := s.loginLimits.Attempt(key); wait > 0 {
			s.recordRateLimitedLogin(r, email, wait)
			apiError(w, http.StatusTooManyRequests,
				"Too many failed sign-in attempts. Try again in "+waitText(wait)+".")
			return
		}
	}
	user, err := auth.Authenticate(s.DB, in.Email, in.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrInactiveUser) {
		s.recordFailedLogin(r, email, err)
		apiError(w, http.StatusUnauthorized, "Invalid credentials or inactive account.")
		return
	}
	if limited {
		s.loginLimits.Succeeded(key)
	}
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	if limited {
		s.rememberDevice(w, r, email)
	}
	remember := ticked(in.Remember)
	token, err := s.Sessions.Create(user.ID, remember)
	if err != nil {
		s.unavailable(w, r, err)
		return
	}
	if remember {
		auth.SetSessionCookie(w, token, auth.RememberedSessionTTL, s.SecureCookies)
	} else {
		auth.SetSessionCookie(w, token, 0, s.SecureCookies)
	}
	s.record(r, audit.Entry{
		UserID:     new(user.ID),
		Action:     audit.ActionLogin,
		ObjectType: "user",
		ObjectID:   new(user.ID),
		Status:     http.StatusOK,
		Details:    audit.Details("Signed in", nil),
	})
	writeJSON(w, http.StatusOK, H{"user": H{
		"id":           user.ID,
		"email":        user.Email,
		"is_superuser": user.IsSuperuser,
	}})
}

// dropsSecureCookies reports whether r comes from a browser that has opened the admin without HTTPS.
// It would answer the next request with 401, and nobody would know why. Browsers make an exception
// for their own computer.
func dropsSecureCookies(r *http.Request) bool {
	from, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || from.Scheme != "http" {
		return false
	}
	host := from.Hostname()
	ip, err := netip.ParseAddr(host)
	return !strings.HasSuffix("."+host, ".localhost") && (err != nil || !ip.IsLoopback())
}

// recordFailedLogin logs the email that was tried and why it failed, never the password.
func (s *Server) recordFailedLogin(r *http.Request, email string, cause error) {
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
func (s *Server) recordRateLimitedLogin(r *http.Request, email string, wait time.Duration) {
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
	sess := currentSession(r)
	s.record(r, audit.Entry{
		UserID:     &sess.UserID,
		Action:     audit.ActionLogout,
		ObjectType: "user",
		ObjectID:   &sess.UserID,
		Status:     http.StatusNoContent,
		Details:    audit.Details("Signed out", nil),
	})
	if err := s.Sessions.Destroy(sess.Token); err != nil {
		s.unavailable(w, r, err)
		return
	}
	auth.ClearSessionCookie(w, s.SecureCookies)
	w.WriteHeader(http.StatusNoContent)
}

// apiMe returns the signed-in account with its permissions, and what the admin needs of the site.
func (s *Server) apiMe(w http.ResponseWriter, r *http.Request) {
	sess := currentSession(r)
	account := s.accountOf(sess.UserID)
	writeJSON(w, http.StatusOK, H{
		"user": H{
			"id":           sess.UserID,
			"email":        sess.Email,
			"is_superuser": sess.Superuser,
			"role":         account.Role,
			"first_name":   account.FirstName,
			"last_name":    account.LastName,
			"time_zone":    account.TimeZone,
			"permissions":  s.currentPermissions(sess),
		},
		"site_name":       s.SiteName,
		"has_pages":       page.AnyPageType(),
		"sites":           s.sitesToChoose(r),
		"trash_days":      s.trashDays(),
		"max_upload_size": max(s.Media.MaxUploadSize(), 0), // 0 means no limit
	})
}

type siteChoice struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// sitesToChoose is empty for a single site, so that nothing in the admin asks for it.
func (s *Server) sitesToChoose(r *http.Request) []siteChoice {
	sites, err := s.Pages.SiteTrees(r.Context())
	if err != nil || len(sites) < 2 || !s.can(r, rbac.PermPageView) {
		return []siteChoice{}
	}
	choices, names := make([]siteChoice, len(sites)), siteNames(sites)
	for i, site := range sites {
		choices[i] = siteChoice{ID: site.ID, Name: names[site.ID]}
	}
	return choices
}

// accountOf returns the parts of the account that the session does not carry.
func (s *Server) accountOf(userID uint) *auth.User {
	u := auth.NewUser() // allocated from the registered model, not a hardcoded one
	if err := lookup.First(s.DB.Select("role", "first_name", "last_name", "time_zone"), u, userID); err != nil {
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
		if s.Enforcer.HasPerm(sess.Role, p) {
			out = append(out, p.Key())
		}
	}
	return out
}
