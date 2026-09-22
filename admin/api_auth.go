package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// apiLogin authenticates with JSON credentials and sets the session cookie.
// Sign-in and failed sign-in are recorded here rather than by the audit
// middleware: a failure has no session to attribute the attempt to, which is
// exactly the case the log exists for, so the attempted email is kept instead.
func (s *Server) apiLogin(c *gin.Context) {
	skipped(c) // recorded below; the middleware must not write a second row
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	user, err := auth.Authenticate(s.db, in.Email, in.Password)
	if err != nil {
		s.recordFailedLogin(c, auth.NormalizeEmail(in.Email), err)
		apiError(c, http.StatusUnauthorized, "Invalid credentials or inactive account.")
		return
	}
	// The role is enforced from memory, so re-apply the stored one on sign-in:
	// that covers accounts created before the role existed as well as projects
	// that create their first users after the admin server was built.
	s.applyRole(user)
	token, err := s.sessions.Create(user.ID, user.Email, user.IsSuperuser)
	if err != nil {
		apiError(c, http.StatusInternalServerError, "session error")
		return
	}
	auth.SetSessionCookie(c, token)
	s.record(c, audit.Entry{
		UserID:     userIDPtr(user.ID),
		Action:     audit.ActionLogin,
		ObjectType: "user",
		ObjectID:   userIDPtr(user.ID),
		Status:     http.StatusOK,
		Details:    jsonDetails("Signed in", ""),
	})
	c.JSON(http.StatusOK, gin.H{"user": gin.H{
		"id":           user.ID,
		"email":        user.Email,
		"is_superuser": user.IsSuperuser,
	}})
}

// recordFailedLogin logs an attempt that did not get in: the email that was
// tried, the address it came from, and why it failed. The password is never
// part of it — not even hashed.
func (s *Server) recordFailedLogin(c *gin.Context, email string, cause error) {
	reason := "wrong email or password"
	if errors.Is(cause, auth.ErrInactiveUser) {
		reason = "account is inactive"
	}
	s.record(c, audit.Entry{
		Action:     audit.ActionLoginFailed,
		ObjectType: "user",
		Status:     http.StatusUnauthorized,
		Details:    jsonDetails("Failed sign-in for "+email, `{"email":`+strconv.Quote(email)+`,"reason":`+strconv.Quote(reason)+`}`),
	})
}

// apiLogout ends the session and clears the cookie. The sign-out is recorded
// before the session goes, because afterwards there is nobody to attribute it
// to.
func (s *Server) apiLogout(c *gin.Context) {
	skipped(c)
	if sess := currentSession(c); sess != nil {
		id := sess.UserID
		s.record(c, audit.Entry{
			UserID:     &id,
			Action:     audit.ActionLogout,
			ObjectType: "user",
			ObjectID:   &id,
			Status:     http.StatusNoContent,
			Details:    jsonDetails("Signed out", ""),
		})
	}
	token, _ := c.Cookie(auth.SessionCookieName)
	s.sessions.Destroy(token)
	auth.ClearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// apiMe returns the current user and the site name for the SPA chrome, plus
// the permissions the account holds (its group's matrix, or every permission
// for a superuser) so the admin can hide the sections it is not allowed to
// open instead of failing them one by one.
func (s *Server) apiMe(c *gin.Context) {
	sess := currentSession(c)
	if sess == nil {
		apiError(c, http.StatusUnauthorized, "not authenticated")
		return
	}
	account := s.accountOf(sess.UserID)
	c.JSON(http.StatusOK, gin.H{
		"user": gin.H{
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
