package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"unicode/utf8"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/rbac"
	"gotail.org/internal/httpstatus"
	"gotail.org/internal/sameorigin"
)

// currentSession returns the authenticated session on the request, or nil.
func currentSession(r *http.Request) *auth.Session {
	return auth.SessionFrom(r.Context())
}

// routePermsKey carries the permissions that guarded checked before the handler could
// read its body, so they can be checked again once the body has arrived.
type routePermsKey struct{}

// guarded lets h answer accounts that hold all of perms, and records what they change.
func (s *Server) guarded(h http.Handler, perms ...rbac.Perm) http.Handler {
	for _, perm := range slices.Backward(perms) {
		h = s.requirePerm(perm, h)
	}
	inner := s.surviving(s.sameOrigin(s.requireSession(s.audited(s.surviving(h))))) // the audit log needs the session, and the answer to a panic
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), routePermsKey{}, perms)))
	})
}

// surviving answers when the code of the project panics in next, such as a hook of one of its models. Otherwise the connection would
// just end, and an editor would be sent to look for a lost network.
func (s *Server) surviving(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := &httpstatus.Recorder{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil && (v == http.ErrAbortHandler || answer.HasAnswered()) {
				panic(v)
			} else if v != nil {
				r = r.WithContext(context.WithoutCancel(r.Context())) // for the log, also when the browser has left
				httpstatus.Forget(w.Header())
				s.fail(w, r, "answering", fmt.Errorf("panic: %v\n%s", v, debug.Stack()))
			}
		}()
		next.ServeHTTP(answer, r)
	})
}

// sameOrigin refuses state-changing browser requests from another origin. The session
// cookie is SameSite=Lax, which keeps it from a cross-site form but not from a page on a
// sibling subdomain (a "same-site" origin). Non-browser clients do not say where they come
// from, and are allowed.
func (s *Server) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := sameorigin.Check(r, s.Pages.BaseURL())
		if err != nil {
			site, _ := s.Pages.SiteForHost(r.Context(), r.Host) // one of several has its own address
			err = sameorigin.Check(r, site.Origin)
		}
		if err != nil {
			s.Logger.Warn("gotail admin: a request from another site was refused", "path", r.URL.Path, "origin", r.Header.Get("Origin"), "host", r.Host,
				"hint", "if the origin is the address of your admin, set Config.BaseURL to it")
			apiError(w, http.StatusForbidden, "This request was sent from another site.")
			return
		}
		next.ServeHTTP(w, r)
	})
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
		if err != nil {
			s.noSession(w, r, err)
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

// recheckRequest runs after a request body has been read. The caller may have been
// deactivated, demoted or had a permission removed while the body was arriving: its
// session is checked again, the request gets the current role, and the route's
// permissions are checked again. Responses are written here.
func (s *Server) recheckRequest(w http.ResponseWriter, r *http.Request) bool {
	sess := currentSession(r)
	if sess == nil {
		return true // sign-in and setup have no session yet
	}
	fresh, err := s.Sessions.GetIn(s.DB.WithContext(r.Context()), sess.Token)
	if err != nil {
		s.noSession(w, r, err)
		return false
	}
	*r = *r.WithContext(auth.WithSession(r.Context(), fresh))
	perms, _ := r.Context().Value(routePermsKey{}).([]rbac.Perm)
	s.roles.WatchPolicies(r.Context())
	for _, perm := range perms {
		if !s.can(r, perm) {
			s.refusePerm(w, r, perm)
			return false
		}
	}
	return true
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

// finished runs h to its end even if the browser leaves, or a save could stop halfway.
func finished(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithoutCancel(r.Context()))
		defer removeFiles(r)
		h(w, r)
	}
}

// removeFiles deletes what a large form has left on the disk. http.Server only does so for the
// request that it has made itself, not for a copy with another context.
func removeFiles(r *http.Request) {
	if r.MultipartForm != nil {
		_ = r.MultipartForm.RemoveAll()
	}
}

// readable refuses an address that is not text, since PostgreSQL cannot search for it.
func readable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.QueryUnescape(r.URL.RawQuery)
		if text := r.URL.Path + query; err != nil || !utf8.ValidString(text) || strings.Contains(text, "\x00") {
			apiError(w, http.StatusBadRequest, "The address has characters that cannot be read.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// accountID is the signed-in account's id, or 0 when there is no session.
func accountID(ctx context.Context) uint {
	if sess := auth.SessionFrom(ctx); sess != nil {
		return sess.UserID
	}
	return 0
}
