package admin

import (
	"net/http"
	"strings"

	"github.com/gotailhq/gotail/core/rbac"
)

// HandleExtension mounts h under /admin/api/ext/<name>. Like the admin's own routes it
// needs a session, admin:access and perm, and it is audited. name is one path segment.
func (s *Server) HandleExtension(name string, perm rbac.Perm, h http.Handler) {
	if name == "" || strings.ContainsAny(name, `/\`) || perm == "" {
		panic("gotail admin: HandleExtension needs a name without slashes and a permission")
	}
	handler := http.Handler(h)
	handler = s.requirePerm(perm)(handler)
	handler = s.requirePerm(rbac.PermAdminAccess)(handler)
	handler = s.auditMiddleware()(handler)
	handler = s.requireAuthJSON()(handler)
	s.routes.Handle("/admin/api/ext/"+name, handler)
	s.routes.Handle("/admin/api/ext/"+name+"/", handler)
}
