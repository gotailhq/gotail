package gotail

import (
	"net/http"

	"github.com/gotailhq/gotail/core/rbac"
)

// RegisterAdminRoute mounts h under /admin/api/ext/<name>/, for accounts that have perm. name is one
// path segment. "POST <name>" answers that method only, which is right for whatever changes something.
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
