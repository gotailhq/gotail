package admin

import (
	"net/http"
	"strings"

	"github.com/gotailhq/gotail/core/rbac"
)

// HandleExtension mounts h under /admin/api/ext/<name>, or for one method: "POST <name>". Like the
// admin's own routes it needs a session, admin:access and perm, and it is audited.
func (s *Server) HandleExtension(name string, perm rbac.Perm, h http.Handler) {
	method, path, one := strings.Cut(name, " ")
	if !one {
		method, path = "", name
	}
	if path == "" || strings.ContainsAny(path, `/\ `) || perm == "" {
		panic("gotail admin: HandleExtension needs a name without slashes and a permission")
	}
	handler := http.Handler(h)
	handler = s.requirePerm(perm)(handler)
	handler = s.requirePerm(rbac.PermAdminAccess)(handler)
	handler = s.auditMiddleware()(handler)
	handler = s.requireAuthJSON()(handler)
	pattern := strings.TrimSpace(method + " /admin/api/ext/" + path)
	s.routes.Handle(pattern, handler)
	s.routes.Handle(pattern+"/", handler)
}
