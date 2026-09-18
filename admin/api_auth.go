package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// apiLogin authenticates with JSON credentials and sets the session cookie.
func (s *Server) apiLogin(c *gin.Context) {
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
	c.JSON(http.StatusOK, gin.H{"user": gin.H{
		"id":           user.ID,
		"email":        user.Email,
		"is_superuser": user.IsSuperuser,
	}})
}

// apiLogout ends the session and clears the cookie.
func (s *Server) apiLogout(c *gin.Context) {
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
	c.JSON(http.StatusOK, gin.H{
		"user": gin.H{
			"id":           sess.UserID,
			"email":        sess.Email,
			"is_superuser": sess.Superuser,
			"role":         s.roleOf(sess.UserID),
			"permissions":  s.currentPermissions(sess),
		},
		"site_name": s.siteName,
	})
}

// roleOf returns the stored group of an account ("" when it has none).
func (s *Server) roleOf(userID uint) string {
	var u auth.User
	if err := s.db.Model(&auth.User{}).Select("role").First(&u, userID).Error; err != nil {
		return ""
	}
	return u.Role
}

// currentPermissions lists the permissions the session holds.
func (s *Server) currentPermissions(sess *auth.Session) []string {
	known := rbac.AllPermissions()
	if sess.Superuser {
		return known
	}
	key := userKey(sess.UserID)
	out := make([]string, 0, len(known))
	for _, p := range known {
		if s.enforcer.HasPerm(key, p) {
			out = append(out, p)
		}
	}
	return out
}
