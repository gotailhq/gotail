package gotail

import (
	"net/http"

	"github.com/gotailhq/gotail/core/rbac"
)

// RegisterAdminRoute mounts h under /admin/api/ext/<name>/ with the admin's own
// session, permission and audit handling, so an extension's endpoints are
// protected like the framework's rather than each re-implementing the session
// check. name is one path segment; perm is what an account must hold.
//
// It may be called before Setup, which is when the admin is built.
func (a *App) RegisterAdminRoute(name string, perm rbac.Perm, h http.Handler) {
	if a.adminSrv != nil {
		a.adminSrv.HandleExtension(name, perm, h)
		return
	}
	a.extRoutes = append(a.extRoutes, extRoute{name: name, perm: perm, handler: h})
}

// extRoute is an extension route registered before the admin existed.
type extRoute struct {
	name    string
	perm    rbac.Perm
	handler http.Handler
}
