package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/streamfield"
)

// listPaging is the parsed query of a list endpoint. Without page or per_page the whole
// list is returned; ID asks for a single item.
type listPaging struct {
	Query   string
	Page    int
	PerPage int // 0 = unpaginated
	ID      uint
	// Exclude leaves out these pages with everything below them, for the move dialog: a
	// page cannot go under itself or under another page that is moving.
	Exclude []uint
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
	for _, part := range strings.Split(q.Get("exclude"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
			p.Exclude = append(p.Exclude, uint(n))
		}
	}
	return p
}

// listFilter parses a comma-separated parameter ("formats=pdf,docx") into a set of
// canonical values. An empty one returns nil, meaning no filter.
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

// matchesFilter reports whether a value is in the set. An empty set matches everything.
func matchesFilter(set map[string]bool, value string) bool {
	return len(set) == 0 || set[streamfield.CanonicalExt(value)]
}

// likePattern builds a LIKE substring pattern with wildcards escaped, for ESCAPE '\'.
func likePattern(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return "%" + q + "%"
}

// apiFieldError is apiError naming the fields at fault, so the editor can open their tab.
func apiFieldError(w http.ResponseWriter, status int, message string, fields ...string) {
	writeJSON(w, status, H{"error": message, "fields": fields})
}

// api registers a route that needs a session, admin:access and perms. admin:access is
// always checked, or a group without it could use the routes that name no permission.
func (s *Server) api(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	s.apiWith(method, pattern, h, append([]rbac.Perm{rbac.PermAdminAccess}, perms...)...)
}

// apiOpen registers a route that needs a session but not admin:access, so that an account
// without access can sign out and be told why it is refused.
func (s *Server) apiOpen(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	s.apiWith(method, pattern, h, perms...)
}

func (s *Server) apiWith(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	handler := http.Handler(h)
	for i := len(perms) - 1; i >= 0; i-- {
		handler = s.requirePerm(perms[i])(handler)
	}
	// Auditing needs the session, so requireAuthJSON has to be outermost.
	handler = s.auditMiddleware()(handler)
	handler = s.requireAuthJSON()(handler)
	s.routes.Handle(method+" "+pattern, handler)
}

// registerRoutes registers the JSON API on mux.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	s.routes = mux

	// These two need no session.
	mux.Handle("POST /admin/api/login", http.HandlerFunc(s.apiLogin))
	mux.Handle("POST /admin/api/setup", http.HandlerFunc(s.apiSetup)) // first-admin creation; token-gated, one-shot

	s.apiOpen("GET", "/admin/api/me", s.apiMe)
	s.apiOpen("POST", "/admin/api/logout", s.apiLogout)
	s.api("GET", "/admin/api/dashboard", s.apiDashboard)

	// No permission of its own: apiSearch leaves out what the account may not see.
	if s.search != nil {
		s.api("GET", "/admin/api/search", s.apiSearch)
	}

	s.api("GET", "/admin/api/pages", s.apiPagesList, rbac.PermPageView)
	s.api("GET", "/admin/api/pages/new", s.apiPageNewForm, rbac.PermPageCreate)
	s.api("POST", "/admin/api/pages", s.apiPageNew, rbac.PermPageCreate)
	s.api("GET", "/admin/api/pages/{id}", s.apiPageGet, rbac.PermPageView)
	s.api("PUT", "/admin/api/pages/{id}", s.apiPageUpdate, rbac.PermPageEdit)
	s.api("POST", "/admin/api/pages/{id}/publish", s.apiPagePublish, rbac.PermPagePublish)
	s.api("POST", "/admin/api/pages/{id}/unpublish", s.apiPageUnpublish, rbac.PermPageUnpublish)
	s.api("DELETE", "/admin/api/pages/{id}", s.apiPageDelete, rbac.PermPageDelete)

	// The permission depends on the action, so the handler checks it (see bulkPagePerms).
	s.api("POST", "/admin/api/pages/bulk", s.apiPagesBulk)

	s.api("GET", "/admin/api/pages/{id}/revisions", s.apiPageRevisions, rbac.PermPageView)
	s.api("GET", "/admin/api/pages/{id}/revisions/diff", s.apiPageRevisionDiff, rbac.PermPageView)
	s.api("GET", "/admin/api/pages/{id}/revisions/{revId}/compare", s.apiPageRevisionCompare, rbac.PermPageView)
	s.api("POST", "/admin/api/pages/{id}/revisions/{revId}/restore", s.apiPageRevisionRestore, rbac.PermPageEdit)

	// The choosers read these lists too, so embedding needs the view permission.
	s.api("GET", "/admin/api/snippet-types", s.apiSnippetTypes, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}", s.apiSnippetList, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/new", s.apiSnippetNewForm, rbac.PermSnippetCreate)
	s.api("POST", "/admin/api/snippets/{table}", s.apiSnippetNew, rbac.PermSnippetCreate)
	s.api("GET", "/admin/api/snippets/{table}/{id}", s.apiSnippetGet, rbac.PermSnippetView)
	s.api("PUT", "/admin/api/snippets/{table}/{id}", s.apiSnippetUpdate, rbac.PermSnippetEdit)
	s.api("DELETE", "/admin/api/snippets/{table}/{id}", s.apiSnippetDelete, rbac.PermSnippetDelete)

	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions", s.apiSnippetRevisions, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions/diff", s.apiSnippetRevisionDiff, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions/{revId}/compare", s.apiSnippetRevisionCompare, rbac.PermSnippetView)
	s.api("POST", "/admin/api/snippets/{table}/{id}/revisions/{revId}/restore", s.apiSnippetRevisionRestore, rbac.PermSnippetEdit)

	s.api("GET", "/admin/api/media", s.apiMediaList, rbac.PermMediaView)
	s.api("GET", "/admin/api/media/{id}", s.apiMediaGet, rbac.PermMediaView)
	s.api("POST", "/admin/api/media/upload", s.apiMediaUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/media/{id}", s.apiMediaUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/media/{id}", s.apiMediaDelete, rbac.PermMediaDelete)

	s.api("GET", "/admin/api/documents", s.apiDocumentList, rbac.PermMediaView)
	s.api("GET", "/admin/api/documents/{id}", s.apiDocumentGet, rbac.PermMediaView)
	s.api("POST", "/admin/api/documents/upload", s.apiDocumentUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/documents/{id}", s.apiDocumentUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/documents/{id}", s.apiDocumentDelete, rbac.PermMediaDelete)

	s.api("GET", "/admin/api/users", s.apiUsersList, rbac.PermUserManage)
	s.api("GET", "/admin/api/users/new", s.apiUserNewForm, rbac.PermUserManage)
	s.api("POST", "/admin/api/users", s.apiUserNew, rbac.PermUserManage)
	// Everyone may open and edit their own profile, so these two handlers check access.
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

	s.api("GET", "/admin/api/audit", s.apiAuditList, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/actions", s.apiAuditActions, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/export.csv", s.apiAuditExport, rbac.PermAuditView)

	s.api("GET", "/admin/api/sites", s.apiSitesList, rbac.PermSettingsView)
	s.api("GET", "/admin/api/sites/new", s.apiSiteNewForm, rbac.PermSettingsEdit)
	s.api("POST", "/admin/api/sites", s.apiSiteNew, rbac.PermSettingsEdit)
	s.api("GET", "/admin/api/sites/{id}", s.apiSiteGet, rbac.PermSettingsEdit)
	s.api("PUT", "/admin/api/sites/{id}", s.apiSiteUpdate, rbac.PermSettingsEdit)
	s.api("DELETE", "/admin/api/sites/{id}", s.apiSiteDelete, rbac.PermSettingsEdit)

	if s.redirects != nil {
		s.api("GET", "/admin/api/redirects", s.apiRedirectsList, rbac.PermSettingsView)
		s.api("GET", "/admin/api/redirects/new", s.apiRedirectNewForm, rbac.PermSettingsEdit)
		s.api("POST", "/admin/api/redirects", s.apiRedirectCreate, rbac.PermSettingsEdit)
		s.api("GET", "/admin/api/redirects/{id}", s.apiRedirectEditForm, rbac.PermSettingsEdit)
		s.api("PUT", "/admin/api/redirects/{id}", s.apiRedirectUpdate, rbac.PermSettingsEdit)
		s.api("DELETE", "/admin/api/redirects/{id}", s.apiRedirectDelete, rbac.PermSettingsEdit)
	}
}

// crumb is one breadcrumb item. URLs are relative to /admin.
type crumb struct {
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
	Last  bool   `json:"last,omitempty"`
}

// urlBase returns the path that public URLs are computed against: the default site's root
// page, or the tree root without a site. It is cached until a site changes.
func (s *Server) urlBase(ctx context.Context) page.Ltree {
	stamp := s.pages.SiteStamp(ctx)
	if v := s.urlBasePath.Load(); v != nil && v.stamp == stamp {
		return v.path
	}
	out := page.Ltree(page.RootPath)
	if site, err := s.pages.FindDefaultSite(ctx); err == nil {
		if root, err := s.pages.GetPage(ctx, site.RootPageID); err == nil {
			out = root.Path
		}
	}
	s.urlBasePath.Store(&urlBaseEntry{stamp: stamp, path: out})
	return out
}

// urlBaseEntry is the cached URL base and the site stamp it was resolved for.
type urlBaseEntry struct {
	stamp string
	path  page.Ltree
}

// pageBreadcrumbs returns the trail from "Pages" to the page, without the hidden root.
func (s *Server) pageBreadcrumbs(ctx context.Context, base *page.BasePage) []crumb {
	out := []crumb{{Label: "Pages", URL: "/pages"}}
	if ancestors, err := s.pages.GetAncestors(ctx, base); err == nil {
		for i := range ancestors {
			a := &ancestors[i]
			if page.IsRoot(a) {
				continue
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

// creatablePageTypes returns every page type but that of the hidden root.
func creatablePageTypes() []string {
	out := make([]string, 0)
	for _, t := range page.AllPageTypes() {
		if t != page.RootPageContentType {
			out = append(out, t)
		}
	}
	return out
}

// The tabs of the page editor.
const (
	contentTab = "Content"
	promoteTab = "Promote"
)

// pageFormFields builds the edit form. Panels declared for a tab (page.Editable and
// page.Promotable) lay it out completely. A tab without panels keeps its default fields,
// minus those the other tab's panels took.
func pageFormFields(p page.PageInterface) []FieldView {
	contentPanels, promotePanels := page.EditPanels(p)
	base := p.GetBasePage()

	specs := objectFields(reflectValueOf(p))
	byName := map[string]fieldSpec{}
	for _, s := range specs {
		byName[s.Name] = s
		byName[s.GoName] = s
	}

	// Both tabs are read first: a default tab leaves out what the other one placed.
	placed := map[string]bool{}
	for _, panels := range [][]page.FieldGroup{contentPanels, promotePanels} {
		for _, g := range panels {
			for _, name := range g.Fields {
				canonical, _ := page.FieldName(p, name)
				placed[canonical] = true
			}
		}
	}
	renderPanels := func(tab string, panels []page.FieldGroup) []FieldView {
		var out []FieldView
		for _, g := range panels {
			for _, name := range g.Fields {
				canonical, _ := page.FieldName(p, name)
				if s, ok := byName[name]; ok {
					fv := fieldViewFromSpec(s)
					fv.Tab, fv.Group = tab, g.Title
					out = append(out, fv)
					continue
				}
				if fv, ok := frameworkField(canonical, base); ok {
					fv.Tab, fv.Group = tab, g.Title
					out = append(out, fv)
				}
			}
		}
		return out
	}

	var content []FieldView
	if len(contentPanels) > 0 {
		// Only for a type that was never registered: checkPanels requires the title.
		if !placed["title"] {
			title, _ := frameworkField("title", base)
			title.Tab = contentTab
			content = append(content, title)
		}
		content = append(content, renderPanels(contentTab, contentPanels)...)
	} else {
		title, _ := frameworkField("title", base)
		title.Tab = contentTab
		content = append(content, title)
		for _, s := range specs {
			if placed[s.Name] {
				continue // a Promote panel took it
			}
			fv := fieldViewFromSpec(s)
			fv.Tab = contentTab
			content = append(content, fv)
		}
	}

	var promote []FieldView
	if len(promotePanels) > 0 {
		promote = renderPanels(promoteTab, promotePanels)
	} else {
		for _, fv := range defaultPromoteFields(base) {
			if placed[fv.Name] {
				continue // a Content panel took it
			}
			fv.Tab = promoteTab
			promote = append(promote, fv)
		}
	}

	return append(content, promote...)
}

// defaultPromoteFields is the Promote tab of a type that declares no panels for it.
func defaultPromoteFields(base *page.BasePage) []FieldView {
	var out []FieldView
	for _, name := range []string{
		"slug", "meta_title", "meta_description", "og_title", "og_description",
		"og_image_id", "canonical_url", "no_index",
	} {
		if fv, ok := frameworkField(name, base); ok {
			out = append(out, fv)
		}
	}
	return out
}

// frameworkField builds a field that every page has, or returns false for another name.
func frameworkField(name string, base *page.BasePage) (FieldView, bool) {
	switch name {
	case "title":
		return FieldView{Name: "title", Label: "Title", Kind: "text", Value: base.Title, Required: true}, true
	case "slug":
		return FieldView{Name: "slug", Label: "Slug", Kind: "text", Value: base.Slug, HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true}, true
	case "meta_title":
		return FieldView{Name: "meta_title", Label: "SEO title", Kind: "text", Value: base.MetaTitle, HelpText: "Shown in search results. Empty uses the page title."}, true
	case "meta_description":
		return FieldView{Name: "meta_description", Label: "SEO description", Kind: "textarea", Value: base.MetaDescription, HelpText: "The line under the title in search results."}, true
	case "og_title":
		return FieldView{Name: "og_title", Label: "Social title", Kind: "text", Value: base.OGTitle, HelpText: "Shown when the page is shared. Empty uses the SEO title."}, true
	case "og_description":
		return FieldView{Name: "og_description", Label: "Social description", Kind: "textarea", Value: base.OGDescription, HelpText: "Shown when the page is shared. Empty uses the SEO description."}, true
	case "og_image_id":
		return FieldView{Name: "og_image_id", Label: "Social image", Kind: "image", Value: ogImageValue(base.OGImageID), HelpText: "Shown when the page is shared."}, true
	case "canonical_url":
		return FieldView{Name: "canonical_url", Label: "Canonical URL", Kind: "text", Value: base.CanonicalURL, HelpText: "The address search engines should credit. Empty uses this page's own URL."}, true
	case "no_index":
		return FieldView{Name: "no_index", Label: "Hide from search engines", Kind: "checkbox", Value: strconv.FormatBool(base.NoIndex), Checked: base.NoIndex, HelpText: "Keeps the page out of search results and out of sitemap.xml."}, true
	}
	return FieldView{}, false
}

func ogImageValue(id *uint) string {
	if id == nil {
		return ""
	}
	return strconv.FormatUint(uint64(*id), 10)
}

// applyBaseFields writes the title, URL and SEO fields from submitted values. A missing
// key is left alone, so that a partial form or an old revision cannot empty a field. A
// field added to frameworkField has to be added here too, or it silently does not save.
func applyBaseFields(b *page.BasePage, vals map[string]string) {
	if v, ok := vals["title"]; ok {
		b.Title = strings.TrimSpace(v)
	}
	if v, ok := vals["slug"]; ok {
		b.Slug = strings.TrimSpace(v)
	}
	if v, ok := vals["meta_title"]; ok {
		b.MetaTitle = v
	}
	if v, ok := vals["meta_description"]; ok {
		b.MetaDescription = v
	}
	if v, ok := vals["og_title"]; ok {
		b.OGTitle = v
	}
	if v, ok := vals["og_description"]; ok {
		b.OGDescription = v
	}
	if v, ok := vals["canonical_url"]; ok {
		b.CanonicalURL = strings.TrimSpace(v)
	}
	if v, ok := vals["no_index"]; ok {
		b.NoIndex = v == "1" || v == "true"
	}
	if v, ok := vals["og_image_id"]; ok {
		b.OGImageID = optionalID(v)
	}
}

// optionalID parses a row id from a form value, or returns nil when there is none.
func optionalID(value string) *uint {
	n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil || n == 0 {
		return nil
	}
	id := uint(n)
	return &id
}

// loadPage loads the page in the route and its concrete type, or answers with an error.
func (s *Server) loadPage(w http.ResponseWriter, r *http.Request) (*page.BasePage, page.PageInterface, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid page id")
		return nil, nil, false
	}
	base, obj, err := s.findPage(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusNotFound, "page not found")
		return nil, nil, false
	}
	return base, obj, true
}

// findPage loads one page and its concrete type. The hidden root is refused.
func (s *Server) findPage(ctx context.Context, id uint) (*page.BasePage, page.PageInterface, error) {
	var base page.BasePage
	if err := s.db.WithContext(ctx).First(&base, id).Error; err != nil {
		return nil, nil, err
	}
	if page.IsRoot(&base) {
		return nil, nil, errRootPage
	}
	obj, err := page.MaterializePage(ctx, s.db, &base)
	if err != nil {
		return nil, nil, err
	}
	return &base, obj, nil
}

var errRootPage = errors.New("page: the root page is not addressable")

// reflectValueOf returns the struct behind a page.
func reflectValueOf(p page.PageInterface) reflect.Value {
	v := reflect.ValueOf(p)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}
