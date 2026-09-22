package admin

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
)

// apiError writes a JSON error response: {"error": "..."}.
func apiError(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"error": msg})
}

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

func parseListPaging(c *gin.Context) listPaging {
	p := listPaging{Query: strings.TrimSpace(c.Query("q")), Page: 1}
	if q := c.Query("page"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			p.Page = n
		}
	}
	if q := c.Query("per_page"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			p.PerPage = n
		} else {
			p.PerPage = defaultPerPage
		}
	}
	if (p.Page > 1 || p.PerPage > 0) && p.PerPage == 0 {
		p.PerPage = defaultPerPage
	}
	if q := c.Query("id"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			p.ID = uint(n)
		}
	}
	return p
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
// redirect.
func (s *Server) requireAuthJSON() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(auth.SessionCookieName)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		sess, ok := s.sessions.Get(token)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		c.Set(auth.SessionContextKey, sess)
		c.Next()
	}
}

// registerRoutes mounts the admin JSON API under /admin/api/*. The React SPA
// is served for every other /admin/* path by the go:embed fallback in the
// root package (client-side routing); authentication is enforced here on the
// API, not on the HTML shell.
func (s *Server) registerRoutes(engine *gin.Engine) {
	r := engine.Group("/admin")

	// Auth (no session required).
	r.POST("/api/login", s.apiLogin)
	r.POST("/api/setup", s.apiSetup) // first-admin creation; token-gated, one-shot

	// Protected JSON API.
	api := r.Group("/api")
	api.Use(s.requireAuthJSON())
	// Audit recording wraps every authenticated request, so a state change is
	// recorded no matter which handler performed it. It runs after the session
	// middleware (it needs to know who acted) and after the handler (it needs the
	// outcome).
	api.Use(s.auditMiddleware())
	{
		api.GET("/me", s.apiMe)
		api.POST("/logout", s.apiLogout)
		api.GET("/dashboard", s.apiDashboard)

		api.GET("/pages", s.apiPagesList)
		api.GET("/pages/new", s.apiPageNewForm)
		api.POST("/pages", s.requirePerm(rbac.PermPageCreate), s.apiPageNew)
		api.GET("/pages/:id", s.apiPageGet)
		api.PUT("/pages/:id", s.requirePerm(rbac.PermPageEdit), s.apiPageUpdate)
		api.POST("/pages/:id/publish", s.requirePerm(rbac.PermPagePublish), s.apiPagePublish)
		api.POST("/pages/:id/unpublish", s.requirePerm(rbac.PermPageUnpublish), s.apiPageUnpublish)
		api.DELETE("/pages/:id", s.requirePerm(rbac.PermPageDelete), s.apiPageDelete)

		api.GET("/pages/:id/revisions", s.apiPageRevisions)
		api.GET("/pages/:id/revisions/diff", s.apiPageRevisionDiff)
		api.GET("/pages/:id/revisions/:revId/compare", s.apiPageRevisionCompare)
		api.POST("/pages/:id/revisions/:revId/restore", s.requirePerm(rbac.PermPageEdit), s.apiPageRevisionRestore)

		api.GET("/snippet-types", s.apiSnippetTypes)
		api.GET("/snippets/:table", s.apiSnippetList)
		api.GET("/snippets/:table/new", s.apiSnippetNewForm)
		api.POST("/snippets/:table", s.requirePerm(rbac.PermSnippetCreate), s.apiSnippetNew)
		api.GET("/snippets/:table/:id", s.apiSnippetGet)
		api.PUT("/snippets/:table/:id", s.requirePerm(rbac.PermSnippetEdit), s.apiSnippetUpdate)
		api.DELETE("/snippets/:table/:id", s.requirePerm(rbac.PermSnippetDelete), s.apiSnippetDelete)

		// A snippet's history, the same four as a page's (api_snippet_revisions.go).
		api.GET("/snippets/:table/:id/revisions", s.apiSnippetRevisions)
		api.GET("/snippets/:table/:id/revisions/diff", s.apiSnippetRevisionDiff)
		api.GET("/snippets/:table/:id/revisions/:revId/compare", s.apiSnippetRevisionCompare)
		api.POST("/snippets/:table/:id/revisions/:revId/restore", s.requirePerm(rbac.PermSnippetEdit), s.apiSnippetRevisionRestore)

		api.GET("/media", s.apiMediaList)
		api.GET("/media/:id", s.apiMediaGet)
		api.POST("/media/upload", s.requirePerm(rbac.PermMediaUpload), s.apiMediaUpload)
		api.PUT("/media/:id", s.requirePerm(rbac.PermMediaEdit), s.apiMediaUpdate)
		api.DELETE("/media/:id", s.requirePerm(rbac.PermMediaDelete), s.apiMediaDelete)

		api.GET("/documents", s.apiDocumentList)
		api.GET("/documents/:id", s.apiDocumentGet)
		api.POST("/documents/upload", s.requirePerm(rbac.PermMediaUpload), s.apiDocumentUpload)
		api.PUT("/documents/:id", s.requirePerm(rbac.PermMediaEdit), s.apiDocumentUpdate)
		api.DELETE("/documents/:id", s.requirePerm(rbac.PermMediaDelete), s.apiDocumentDelete)

		api.GET("/users", s.requirePerm(rbac.PermUserManage), s.apiUsersList)
		api.GET("/users/new", s.requirePerm(rbac.PermUserManage), s.apiUserNewForm)
		api.POST("/users", s.requirePerm(rbac.PermUserManage), s.apiUserNew)
		// Reading and editing one account also covers your own profile, which
		// every signed-in user may open (the sidebar links to it); see
		// apiUserGet/apiUserUpdate.
		api.GET("/users/:id", s.apiUserGet)
		api.PUT("/users/:id", s.apiUserUpdate)
		api.DELETE("/users/:id", s.requirePerm(rbac.PermUserManage), s.apiUserDelete)
		api.POST("/users/:id/toggle-active", s.requirePerm(rbac.PermUserManage), s.apiUserToggleActive)
		api.POST("/users/:id/toggle-superuser", s.requirePerm(rbac.PermUserManage), s.apiUserToggleSuperuser)

		// Groups (the role matrix), managed from Settings → Groups.
		api.GET("/roles", s.requirePerm(rbac.PermSettingsView), s.apiRolesList)
		api.GET("/roles/new", s.requirePerm(rbac.PermSettingsEdit), s.apiRoleNewForm)
		api.POST("/roles", s.requirePerm(rbac.PermSettingsEdit), s.apiRoleCreate)
		api.GET("/permissions", s.requirePerm(rbac.PermSettingsView), s.apiPermissions)
		api.GET("/roles/:name", s.requirePerm(rbac.PermSettingsView), s.apiRoleGet)
		api.PUT("/roles/:name", s.requirePerm(rbac.PermSettingsEdit), s.apiRoleUpdate)
		api.DELETE("/roles/:name", s.requirePerm(rbac.PermSettingsEdit), s.apiRoleDelete)

		api.GET("/settings", s.apiSettings)
		api.GET("/settings-types", s.apiSettingTypes)
		api.GET("/settings/:table", s.requirePerm(rbac.PermSettingsView), s.apiSettingGet)
		api.PUT("/settings/:table", s.requirePerm(rbac.PermSettingsEdit), s.apiSettingSave)

		// Audit log (read-only; the log itself is written by the middleware).
		api.GET("/audit", s.requirePerm(rbac.PermAuditView), s.apiAuditList)
		api.GET("/audit/actions", s.requirePerm(rbac.PermAuditView), s.apiAuditActions)
		api.GET("/audit/export.csv", s.requirePerm(rbac.PermAuditView), s.apiAuditExport)
		api.GET("/sites", s.requirePerm(rbac.PermSettingsView), s.apiSitesList)
		api.GET("/sites/new", s.requirePerm(rbac.PermSettingsEdit), s.apiSiteNewForm)
		api.POST("/sites", s.requirePerm(rbac.PermSettingsEdit), s.apiSiteNew)
		api.GET("/sites/:id", s.requirePerm(rbac.PermSettingsEdit), s.apiSiteGet)
		api.PUT("/sites/:id", s.requirePerm(rbac.PermSettingsEdit), s.apiSiteUpdate)
		api.DELETE("/sites/:id", s.requirePerm(rbac.PermSettingsEdit), s.apiSiteDelete)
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
func (s *Server) loadPage(c *gin.Context) (*page.BasePage, page.PageInterface, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid page id")
		return nil, nil, false
	}
	var base page.BasePage
	if err := s.db.WithContext(c.Request.Context()).First(&base, id).Error; err != nil {
		apiError(c, http.StatusNotFound, "page not found")
		return nil, nil, false
	}
	if page.IsRoot(&base) {
		apiError(c, http.StatusNotFound, "page not found")
		return nil, nil, false
	}
	obj, err := page.MaterializePage(c.Request.Context(), s.db, &base)
	if err != nil {
		apiError(c, http.StatusInternalServerError, "materialize: "+err.Error())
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
