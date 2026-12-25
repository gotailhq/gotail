package gotail

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"

	"gotail.org/core/auth"
	"gotail.org/core/rbac"
	"gotail.org/internal/admin"
)

// mountAdmin mounts the JSON API of the admin, and the React app that uses it.
func (a *App) mountAdmin() {
	options := admin.Options{
		Mux:       a.mux,
		DB:        a.db,
		Sessions:  a.sessions,
		Enforcer:  a.enforcer,
		Pages:     a.pages,
		Media:     a.mediaStore,
		Search:    a.search,
		Redirects: a.Redirects(),
		Logger:    a.logger,
		SiteName:  a.cfg.SiteName,
		// Over plain HTTP a browser would not send a Secure cookie back.
		SecureCookies:         strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://"),
		DisableAudit:          a.cfg.DisableAudit,
		RevisionMax:           a.cfg.RevisionMaxPerObject,
		LoginRateLimitMax:     a.cfg.LoginRateLimitMax,
		DisableLoginRateLimit: a.cfg.DisableLoginRateLimit,
	}
	if a.previewAt != nil {
		options.PreviewURL = a.previewOf
	}
	a.adminSrv = admin.NewServer(options)
	for _, r := range a.extRoutes {
		a.adminSrv.HandleExtension(r.name, r.perm, r.handler)
	}
	a.extRoutes = nil

	// The React app answers every other address below /admin.
	shown := brand{site: a.cfg.SiteName, name: a.cfg.AdminName, logo: a.cfg.AdminLogo}
	spa := func(w http.ResponseWriter, r *http.Request) { serveSPA(w, r, shown, a.extras) }
	a.mux.HandleFunc("/admin/", spa)
	a.mux.HandleFunc("/admin", spa)
}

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

// ErrSuperuserExists is returned by CreateSuperuser when a superuser already exists.
var ErrSuperuserExists = errors.New("gotail: superuser already exists")

// CreateSuperuser creates the first superuser from code and closes the setup page.
func (a *App) CreateSuperuser(email, password, firstName, lastName string) (*auth.User, error) {
	n, err := auth.CountSuperusers(context.Background(), a.db)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrSuperuserExists
	}
	u, err := auth.CreateSuperuser(a.db, email, password, firstName, lastName)
	if err != nil {
		return nil, err
	}
	if a.adminSrv != nil {
		a.adminSrv.SetSetupToken("")
	}
	return u, nil
}

// setupLink returns the link for creating the first admin, or "" when a superuser
// exists. The token is only printed to stdout, so that no visitor can use the endpoint.
func (a *App) setupLink(addr string) string {
	if a.adminSrv == nil {
		return ""
	}
	n, err := auth.CountSuperusers(context.Background(), a.db)
	if err != nil || n > 0 {
		return ""
	}
	token := rand.Text() // whoever has it becomes a superuser
	a.adminSrv.SetSetupToken(token)

	return a.publicBase(addr) + "/admin/setup?token=" + token
}
