package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotails/core/auth"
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

// apiMe returns the current user and the site name for the SPA chrome.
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
		},
		"site_name": s.siteName,
	})
}
