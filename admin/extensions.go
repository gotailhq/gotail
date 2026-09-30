package admin

import (
	"net/http"
	"strings"

	"github.com/gotailhq/gotail/core/rbac"
)

// HandleExtension mounts h under /admin/api/ext/<name>/ with the session,
// permission and audit handling the admin's own routes have: a request with no
// session is refused with 401, one whose account lacks the permission with 403,
// and the refusal is recorded in the audit log. name is one path segment.
//
// It exists so an extension's endpoints are protected like the framework's
// instead of each one re-implementing the session check.
func (s *Server) HandleExtension(name string, perm rbac.Perm, h http.Handler) {
	if name == "" || strings.ContainsAny(name, `/\`) || perm == "" {
		panic("gotail admin: HandleExtension needs a name without slashes and a permission")
	}
	handler := http.Handler(h)
	handler = s.requirePerm(perm)(handler)
	handler = s.requirePerm(rbac.PermAdminAccess)(handler)
	// The audit middleware is outside the permission checks, so a refusal is
	// recorded by the same middleware that records the framework's own.
	handler = s.auditMiddleware()(handler)
	handler = s.requireAuthJSON()(handler)
	s.routes.Handle("/admin/api/ext/"+name, handler)
	s.routes.Handle("/admin/api/ext/"+name+"/", handler)
}
