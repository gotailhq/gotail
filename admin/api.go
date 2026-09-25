package admin

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/streamfield"
)

// listPaging is the parsed ?q / ?page / ?per_page / ?id query params shared
// by the list endpoints. Without page or per_page the caller returns the full
// (optionally searched) list; with either, rows are sliced to one page. ID
// restricts the result to a single item — picker trigger cards use it to
// resolve a pre-selected value without loading the whole library.
type listPaging struct {
	Query   string
	Page    int
	PerPage int // 0 = unpaginated
	ID      uint
}

const defaultPerPage = 20

func parseListPaging(r *http.Request) listPaging {
	q := r.URL.Query()
	p := listPaging{Query: strings.TrimSpace(q.Get("q")), Page: 1}
	if v := q.Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.Page = n
		}
	}
	if v := q.Get("per_page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.PerPage = n
		} else {
			p.PerPage = defaultPerPage
		}
	}
	if (p.Page > 1 || p.PerPage > 0) && p.PerPage == 0 {
		p.PerPage = defaultPerPage
	}
	if v := q.Get("id"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.ID = uint(n)
		}
	}
	return p
}

// listFilter parses a comma-separated list parameter ("types=shop.ProductPage",
// "formats=pdf,docx") into a set of canonical values. An empty value returns
// nil, which callers read as "no filter" — an unconstrained chooser asks for
// everything, and its request carries no such parameter at all.
func listFilter(raw string) map[string]bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		if part = streamfield.CanonicalExt(strings.TrimSpace(part)); part != "" {
			out[part] = true
		}
	}
	return out
}

// matchesFilter reports whether a canonical value is in the set, treating an
// empty set as "everything".
func matchesFilter(set map[string]bool, value string) bool {
	return len(set) == 0 || set[streamfield.CanonicalExt(value)]
}

// slicePage reports the total count and the [start:end) slice of rows for
// the requested page. Unpaginated requests return the whole slice.
func slicePage[T any](rows []T, p listPaging) (total int, start, end int) {
	total = len(rows)
	if p.PerPage == 0 {
		return total, 0, total
	}
	start = (p.Page - 1) * p.PerPage
	end = start + p.PerPage
	if start > total {
		start, end = total, total
	}
	if end > total {
		end = total
	}
	return total, start, end
}

// likePattern builds a SQL LIKE substring pattern with % and _ escaped so a
// literal search term is not treated as wildcards. Pair with ESCAPE '\'.
func likePattern(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return "%" + q + "%"
}

// requireAuthJSON is the API variant of session auth: unauthenticated
// requests get a 401 (the SPA navigates to /login) instead of an HTTP
// redirect. (See middleware.go.)

// api registers one JSON API route: the session middleware, the audit
// middleware, the admin-access gate, and the permission checks it is given, in
// that order.
//
// admin:access is required on every route, not only on the ones that name a
// permission of their own. Without it a group could reach the endpoints that
// carry no permission (the page tree, the libraries, search) while being
// refused the ones that do — "this group may not use the admin" has to be true
// of the admin, not of a handful of screens. Routes that must answer before
// that question can be asked are registered with apiOpen.
func (s *Server) api(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	s.apiWith(method, pattern, h, append([]rbac.Perm{rbac.PermAdminAccess}, perms...)...)
}

// apiOpen registers a JSON API route that answers without admin:access: signing
// in, signing out, and asking who you are. They are what an account without
// access is still allowed to do — it can end its session, and the admin can
// tell it why it is refused instead of failing every screen at once.
func (s *Server) apiOpen(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	s.apiWith(method, pattern, h, perms...)
}

func (s *Server) apiWith(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	handler := http.Handler(h)
	// Permissions are checked inside the audit middleware, so a refusal is
	// recorded by it.
	for i := len(perms) - 1; i >= 0; i-- {
		handler = s.requirePerm(perms[i])(handler)
	}
	handler = s.auditMiddleware()(handler)
	handler = s.requireAuthJSON()(handler)
	s.routes.Handle(method+" "+pattern, handler)
}

// registerRoutes mounts the admin JSON API under /admin/api/*. The React SPA
// is served for every other /admin/* path by the go:embed fallback in the
// root package (client-side routing); authentication is enforced here on the
// API, not on the HTML shell.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	// The route table below is registered on whichever mux is being filled: the
	// server's own (NewServer) or the application's (Mount). Registration is a
	// startup, single-threaded affair, so one field is enough and keeps the
	// table readable.
	s.routes = mux

	// Auth (no session required; recorded where it happens, not by the
	// middleware).
	mux.Handle("POST /admin/api/login", http.HandlerFunc(s.apiLogin))
	mux.Handle("POST /admin/api/setup", http.HandlerFunc(s.apiSetup)) // first-admin creation; token-gated, one-shot

	// Who the account is and how to end the session: both answer without
	// admin:access, so an account that may not use the admin is told so once and
	// can still sign out (the SPA reads /me to decide).
	s.apiOpen("GET", "/admin/api/me", s.apiMe)
	s.apiOpen("POST", "/admin/api/logout", s.apiLogout)
	s.api("GET", "/admin/api/dashboard", s.apiDashboard)

	// The search box. It is not gated on a permission of its own: every account
	// may search, and apiSearch filters the results to the sections the
	// account's group can open.
	if s.search != nil {
		s.api("GET", "/admin/api/search", s.apiSearch)
	}

	s.api("GET", "/admin/api/pages", s.apiPagesList)
	s.api("GET", "/admin/api/pages/new", s.apiPageNewForm)
	s.api("POST", "/admin/api/pages", s.apiPageNew, rbac.PermPageCreate)
	s.api("GET", "/admin/api/pages/{id}", s.apiPageGet)
	s.api("PUT", "/admin/api/pages/{id}", s.apiPageUpdate, rbac.PermPageEdit)
	s.api("POST", "/admin/api/pages/{id}/publish", s.apiPagePublish, rbac.PermPagePublish)
	s.api("POST", "/admin/api/pages/{id}/unpublish", s.apiPageUnpublish, rbac.PermPageUnpublish)
	s.api("DELETE", "/admin/api/pages/{id}", s.apiPageDelete, rbac.PermPageDelete)

	s.api("GET", "/admin/api/pages/{id}/revisions", s.apiPageRevisions)
	s.api("GET", "/admin/api/pages/{id}/revisions/diff", s.apiPageRevisionDiff)
	s.api("GET", "/admin/api/pages/{id}/revisions/{revId}/compare", s.apiPageRevisionCompare)
	s.api("POST", "/admin/api/pages/{id}/revisions/{revId}/restore", s.apiPageRevisionRestore, rbac.PermPageEdit)

	s.api("GET", "/admin/api/snippet-types", s.apiSnippetTypes)
	s.api("GET", "/admin/api/snippets/{table}", s.apiSnippetList)
	s.api("GET", "/admin/api/snippets/{table}/new", s.apiSnippetNewForm)
	s.api("POST", "/admin/api/snippets/{table}", s.apiSnippetNew, rbac.PermSnippetCreate)
	s.api("GET", "/admin/api/snippets/{table}/{id}", s.apiSnippetGet)
	s.api("PUT", "/admin/api/snippets/{table}/{id}", s.apiSnippetUpdate, rbac.PermSnippetEdit)
	s.api("DELETE", "/admin/api/snippets/{table}/{id}", s.apiSnippetDelete, rbac.PermSnippetDelete)

	// A snippet's history, the same four as a page's (api_snippet_revisions.go).
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions", s.apiSnippetRevisions)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions/diff", s.apiSnippetRevisionDiff)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions/{revId}/compare", s.apiSnippetRevisionCompare)
	s.api("POST", "/admin/api/snippets/{table}/{id}/revisions/{revId}/restore", s.apiSnippetRevisionRestore, rbac.PermSnippetEdit)

	s.api("GET", "/admin/api/media", s.apiMediaList)
	s.api("GET", "/admin/api/media/{id}", s.apiMediaGet)
	s.api("POST", "/admin/api/media/upload", s.apiMediaUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/media/{id}", s.apiMediaUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/media/{id}", s.apiMediaDelete, rbac.PermMediaDelete)

	s.api("GET", "/admin/api/documents", s.apiDocumentList)
	s.api("GET", "/admin/api/documents/{id}", s.apiDocumentGet)
	s.api("POST", "/admin/api/documents/upload", s.apiDocumentUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/documents/{id}", s.apiDocumentUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/documents/{id}", s.apiDocumentDelete, rbac.PermMediaDelete)

	s.api("GET", "/admin/api/users", s.apiUsersList, rbac.PermUserManage)
	s.api("GET", "/admin/api/users/new", s.apiUserNewForm, rbac.PermUserManage)
	s.api("POST", "/admin/api/users", s.apiUserNew, rbac.PermUserManage)
	// Reading and editing one account also covers your own profile, which every
	// signed-in user may open (the sidebar links to it); see apiUserGet and
	// apiUserUpdate, which check self-access themselves.
	s.api("GET", "/admin/api/users/{id}", s.apiUserGet)
	s.api("PUT", "/admin/api/users/{id}", s.apiUserUpdate)
	s.api("DELETE", "/admin/api/users/{id}", s.apiUserDelete, rbac.PermUserManage)
	s.api("POST", "/admin/api/users/{id}/toggle-active", s.apiUserToggleActive, rbac.PermUserManage)
	s.api("POST", "/admin/api/users/{id}/toggle-superuser", s.apiUserToggleSuperuser, rbac.PermUserManage)

	// Groups (the role matrix), managed from Settings → Groups.
	s.api("GET", "/admin/api/roles", s.apiRolesList, rbac.PermSettingsView)
	s.api("GET", "/admin/api/roles/new", s.apiRoleNewForm, rbac.PermSettingsEdit)
	s.api("POST", "/admin/api/roles", s.apiRoleCreate, rbac.PermSettingsEdit)
	s.api("GET", "/admin/api/permissions", s.apiPermissions, rbac.PermSettingsView)
	s.api("GET", "/admin/api/roles/{name}", s.apiRoleGet, rbac.PermSettingsView)
	s.api("PUT", "/admin/api/roles/{name}", s.apiRoleUpdate, rbac.PermSettingsEdit)
	s.api("DELETE", "/admin/api/roles/{name}", s.apiRoleDelete, rbac.PermSettingsEdit)

	s.api("GET", "/admin/api/settings", s.apiSettings)
	s.api("GET", "/admin/api/settings-types", s.apiSettingTypes)
	s.api("GET", "/admin/api/settings/{table}", s.apiSettingGet, rbac.PermSettingsView)
	s.api("PUT", "/admin/api/settings/{table}", s.apiSettingSave, rbac.PermSettingsEdit)

	// Audit log (read-only; the log itself is written by the middleware).
	s.api("GET", "/admin/api/audit", s.apiAuditList, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/actions", s.apiAuditActions, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/export.csv", s.apiAuditExport, rbac.PermAuditView)

	s.api("GET", "/admin/api/sites", s.apiSitesList, rbac.PermSettingsView)
	s.api("GET", "/admin/api/sites/new", s.apiSiteNewForm, rbac.PermSettingsEdit)
	s.api("POST", "/admin/api/sites", s.apiSiteNew, rbac.PermSettingsEdit)
	s.api("GET", "/admin/api/sites/{id}", s.apiSiteGet, rbac.PermSettingsEdit)
	s.api("PUT", "/admin/api/sites/{id}", s.apiSiteUpdate, rbac.PermSettingsEdit)
	s.api("DELETE", "/admin/api/sites/{id}", s.apiSiteDelete, rbac.PermSettingsEdit)

	// Redirects (Settings → Redirects). Like the audit log, the whole section
	// disappears when a project turns it off (Config.DisableRedirects): the
	// routes are not registered at all, so they answer 404 rather than refusing
	// for lack of a permission.
	if s.redirects != nil {
		s.api("GET", "/admin/api/redirects", s.apiRedirectsList, rbac.PermSettingsView)
		s.api("GET", "/admin/api/redirects/new", s.apiRedirectNewForm, rbac.PermSettingsEdit)
		s.api("POST", "/admin/api/redirects", s.apiRedirectCreate, rbac.PermSettingsEdit)
		s.api("GET", "/admin/api/redirects/{id}", s.apiRedirectEditForm, rbac.PermSettingsEdit)
		s.api("PUT", "/admin/api/redirects/{id}", s.apiRedirectUpdate, rbac.PermSettingsEdit)
		s.api("DELETE", "/admin/api/redirects/{id}", s.apiRedirectDelete, rbac.PermSettingsEdit)
	}
}

// crumb is one breadcrumb item in the JSON API. URLs are SPA-relative (the
// router basename is /admin).
type crumb struct {
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
	Last  bool   `json:"last,omitempty"`
}

// urlBase returns the path that public URLs are computed against: the default
// site's root page, or the tree root when no site exists yet (a project that
// has not been given a site still gets sensible URLs). The answer is cached
// for the life of the server, since it is the same for every row and every
// request until a site is edited.
func (s *Server) urlBase(ctx context.Context) page.Ltree {
	if v := s.urlBasePath.Load(); v != nil {
		return page.Ltree(*v)
	}
	out := page.Ltree(page.RootPath)
	if site, err := s.pages.FindDefaultSite(ctx); err == nil {
		if root, err := s.pages.GetPage(ctx, site.RootPageID); err == nil {
			out = root.Path
		}
	}
	p := string(out)
	s.urlBasePath.Store(&p)
	return out
}

// pageBreadcrumbs builds the edit-page trail from the ltree path: "Pages",
// every ancestor, and the page itself. The hidden abstract root is never
// shown; a missing ancestor (an orphan) is skipped rather than failing the
// request. The ancestors come from one query, not one per path segment.
func (s *Server) pageBreadcrumbs(ctx context.Context, base *page.BasePage) []crumb {
	out := []crumb{{Label: "Pages", URL: "/pages"}}
	if ancestors, err := s.pages.GetAncestors(ctx, base); err == nil {
		for i := range ancestors {
			a := &ancestors[i]
			if page.IsRoot(a) {
				continue // segs[0] is the hidden abstract root
			}
			out = append(out, crumb{Label: a.Title, URL: "/pages/" + strconv.FormatUint(uint64(a.ID), 10)})
		}
	}
	out = append(out, crumb{Label: base.Title})
	if n := len(out); n > 0 {
		out[n-1].Last = true
	}
	return out
}

// creatablePageTypes returns the page types offered on the create form; the
// hidden abstract root is never creatable.
func creatablePageTypes() []string {
	out := make([]string, 0)
	for _, t := range page.AllPageTypes() {
		if t != page.RootPageContentType {
			out = append(out, t)
		}
	}
	return out
}

// pageFormFields builds the edit form: base fields first, then the
// content-type-specific fields.
func pageFormFields(p page.PageInterface) []FieldView {
	base := p.GetBasePage()
	fields := []FieldView{
		{Name: "title", Label: "Title", Kind: "text", Value: base.Title, Required: true},
		{Name: "slug", Label: "Slug", Kind: "text", Value: base.Slug, HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true},
		{Name: "meta_title", Label: "SEO title", Kind: "text", Value: base.MetaTitle},
		{Name: "meta_description", Label: "SEO description", Kind: "textarea", Value: base.MetaDescription},
	}
	for _, f := range objectFields(reflectValueOf(p)) {
		fields = append(fields, fieldViewFromSpec(f))
	}
	return fields
}

// loadPage loads the page by path param and materializes its concrete type.
// The hidden abstract root is not addressable from any page route.
func (s *Server) loadPage(w http.ResponseWriter, r *http.Request) (*page.BasePage, page.PageInterface, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid page id")
		return nil, nil, false
	}
	var base page.BasePage
	if err := s.db.WithContext(r.Context()).First(&base, id).Error; err != nil {
		apiError(w, http.StatusNotFound, "page not found")
		return nil, nil, false
	}
	if page.IsRoot(&base) {
		apiError(w, http.StatusNotFound, "page not found")
		return nil, nil, false
	}
	obj, err := page.MaterializePage(r.Context(), s.db, &base)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "materialize: "+err.Error())
		return nil, nil, false
	}
	return &base, obj, true
}

// reflectValueOf returns the reflect.Value of the struct behind a
// PageInterface (dereferenced to the struct itself).
func reflectValueOf(p page.PageInterface) reflect.Value {
	v := reflect.ValueOf(p)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}
