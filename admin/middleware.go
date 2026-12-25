package admin

import (
	"errors"
	"net/http"
	"slices"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/rbac"
)

// currentSession returns the authenticated session on the request, or nil.
func currentSession(r *http.Request) *auth.Session {
	return auth.SessionFrom(r.Context())
}

// guarded lets h answer accounts that hold all of perms, and records what they change.
func (s *Server) guarded(h http.Handler, perms ...rbac.Perm) http.Handler {
	for _, perm := range slices.Backward(perms) {
		h = s.requirePerm(perm, h)
	}
	return s.requireSession(s.audited(h)) // the audit log needs the session
}

// requireSession puts the session on the context, or answers 401 without a valid one.
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(auth.SessionCookieName)
		if err != nil {
			apiError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		sess, err := s.Sessions.Get(cookie.Value)
		if errors.Is(err, auth.ErrNoSession) {
			apiError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if err != nil {
			s.unavailable(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithSession(r.Context(), sess)))
	})
}

// can reports whether the request's account holds perm. A superuser holds them all.
func (s *Server) can(r *http.Request, perm rbac.Perm) bool {
	sess := currentSession(r)
	return sess != nil && (sess.Superuser || s.Enforcer.HasPerm(sess.Role, perm))
}

// beyondCaller returns the permissions that the caller does not hold and so may not grant.
func (s *Server) beyondCaller(r *http.Request, perms []rbac.Perm) []rbac.Perm {
	var out []rbac.Perm
	for _, p := range perms {
		if rbac.IsPermission(p.Key()) && !s.can(r, p) {
			out = append(out, p)
		}
	}
	return out
}

// requirePerm lets superusers and holders of perm through. Refusals are audited.
func (s *Server) requirePerm(perm rbac.Perm, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.roles.WatchPolicies(r.Context()) // picks up changes made by another instance
		if !s.can(r, perm) {
			s.refusePerm(w, r, perm)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) refusePerm(w http.ResponseWriter, r *http.Request, perm rbac.Perm) {
	s.recordAction(r, audit.ActionViewForbidden, "permission", http.StatusForbidden,
		"Refused "+perm.Key()+" on "+r.Method+" "+routePattern(r))
	apiError(w, http.StatusForbidden, "permission denied")
}
