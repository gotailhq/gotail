package admin

import (
	"net/http"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// currentSession returns the authenticated session on the request, or nil.
func currentSession(r *http.Request) *auth.Session {
	return auth.SessionFrom(r.Context())
}

// requireAuthJSON is the API variant of session auth: unauthenticated requests
// get a 401 (the SPA navigates to /login) instead of a redirect to an HTML
// login page. The session is stored on the request context, where handlers and
// the audit middleware read it.
func (s *Server) requireAuthJSON() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(auth.SessionCookieName)
			if err != nil {
				apiError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			sess, ok := s.sessions.Get(cookie.Value)
			if !ok {
				apiError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			next.ServeHTTP(w, r.WithContext(auth.WithSession(r.Context(), sess)))
		})
	}
}

// requirePerm allows the request only if the session's user is a superuser or
// holds the permission. A refusal is recorded in the audit log: "who tried and
// was not allowed" is the other half of a security trail.
//
// This mirrors what rbac.Perm.Allows answers for an account, with one addition:
// it also has to insist on a session, since it guards an HTTP route.
func (s *Server) requirePerm(perm rbac.Perm) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess := currentSession(r)
			if sess == nil {
				apiError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			// Policies, and the groups accounts hold, written by another instance
			// are picked up here.
			if s.roles.WatchPolicies(r.Context()) {
				s.syncRoles()
			}
			if sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), perm) {
				next.ServeHTTP(w, r)
				return
			}
			id := sess.UserID
			s.recordAction(r, &id, audit.ActionViewForbidden, "permission", nil, http.StatusForbidden,
				"Refused "+perm.Key()+" on "+r.Method+" "+routePattern(r))
			apiError(w, http.StatusForbidden, "permission denied")
		})
	}
}
