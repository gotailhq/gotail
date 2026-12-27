package admin

import (
	"fmt"
	"net/http"
	"strings"

	"gotail.org/core/rbac"
)

// HandleExtension mounts h under /admin/api/ext/<name>, or for one method: "POST <name>". Like the
// admin's own routes it needs a session, admin:access and perm, and it is audited.
func (s *Server) HandleExtension(name string, perm rbac.Perm, h http.Handler) {
	method, path, one := strings.Cut(name, " ")
	if !one {
		method, path = "", name
	}
	if path == "" || strings.ContainsAny(path, `/\ `) {
		panic(fmt.Sprintf("gotail: RegisterAdminRoute(%q): the name has to be one word, and the route gets everything below it as well", name))
	}
	if perm == "" {
		panic(fmt.Sprintf("gotail: RegisterAdminRoute(%q) needs a permission", name))
	}
	handler := s.guarded(h, rbac.PermAdminAccess, perm)
	pattern := strings.TrimSpace(method + " /admin/api/ext/" + path)
	s.Mux.Handle(pattern, handler)
	s.Mux.Handle(pattern+"/", handler)
}
