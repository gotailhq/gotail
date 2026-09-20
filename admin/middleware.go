package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// currentSession returns the authenticated session stored in the Gin context
// by requireAuthJSON, or nil.
func currentSession(c *gin.Context) *auth.Session {
	s, _ := c.Get(auth.SessionContextKey)
	sess, _ := s.(*auth.Session)
	return sess
}

// requirePerm allows the request only if the session's user is a superuser or
// holds the permission. A refusal is recorded in the audit log: "who tried and
// was not allowed" is the other half of a security trail.
//
// This mirrors what rbac.Perm.Allows answers for an account, with one addition:
// it also has to insist on a session, since it guards an HTTP route.
func (s *Server) requirePerm(perm rbac.Perm) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess := currentSession(c)
		if sess == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		if sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), perm) {
			c.Next()
			return
		}
		id := sess.UserID
		s.recordAction(c, &id, audit.ActionViewForbidden, "permission", nil, http.StatusForbidden,
			"Refused "+perm.Key()+" on "+c.Request.Method+" "+c.FullPath())
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission denied"})
	}
}
