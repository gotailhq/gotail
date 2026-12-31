package admin

import (
	"net/http"

	"gotail.org/core/rbac"
	"gotail.org/internal/trash"
)

// api registers a route that needs a session, admin:access and perms. admin:access is
// always checked, or a group without it could use the routes that name no permission.
func (s *Server) api(method, pattern string, h http.HandlerFunc, perms ...rbac.Perm) {
	s.Mux.Handle(method+" "+pattern, s.guarded(readable(finished(h)), append([]rbac.Perm{rbac.PermAdminAccess}, perms...)...))
}

// apiOpen registers a route that needs a session but not admin:access, so that an account
// without access can sign out and be told why it is refused.
func (s *Server) apiOpen(method, pattern string, h http.HandlerFunc) {
	s.Mux.Handle(method+" "+pattern, s.guarded(readable(finished(h))))
}

func (s *Server) registerRoutes() {
	s.Mux.HandleFunc("/admin/api/", func(w http.ResponseWriter, r *http.Request) {
		apiError(w, http.StatusNotFound, "The admin has no such address.")
	})

	// These two need no session.
	s.Mux.Handle("POST /admin/api/login", s.surviving(s.sameOrigin(http.HandlerFunc(s.apiLogin))))
	s.Mux.HandleFunc("GET /admin/api/setup", s.apiSetupOpen)
	s.Mux.Handle("POST /admin/api/setup", s.surviving(s.sameOrigin(http.HandlerFunc(s.apiSetup)))) // first-admin creation; token-gated, one-shot

	s.apiOpen("GET", "/admin/api/me", s.apiMe)
	s.apiOpen("POST", "/admin/api/logout", s.apiLogout)
	s.api("GET", "/admin/api/dashboard", s.apiDashboard)

	// No permission of their own: they leave out what the account may not see.
	if s.Search != nil {
		s.api("GET", "/admin/api/search", s.apiSearch)
		s.api("GET", "/admin/api/search/opened", s.apiOpened)
	}

	s.api("GET", "/admin/api/pages", s.apiPagesList, rbac.PermPageView)
	s.api("GET", "/admin/api/pages/new", s.apiPageNewForm, rbac.PermPageCreate)
	s.api("GET", "/admin/api/pages/uses", s.apiPageUses, rbac.PermPageView)
	s.api("POST", "/admin/api/pages", s.apiPageNew, rbac.PermPageCreate)
	s.api("GET", "/admin/api/pages/{id}", s.apiPageGet, rbac.PermPageView)
	s.api("PUT", "/admin/api/pages/{id}", s.apiPageUpdate, rbac.PermPageEdit)
	s.api("PUT", "/admin/api/pages/{id}/preview", s.apiPagePreview, rbac.PermPageView)
	s.api("POST", "/admin/api/pages/{id}/duplicate", s.apiPageDuplicate, rbac.PermPageCreate)
	s.api("POST", "/admin/api/pages/{id}/publish", s.apiPagePublish, rbac.PermPagePublish)
	s.api("POST", "/admin/api/pages/{id}/unpublish", s.apiPageUnpublish, rbac.PermPageUnpublish)
	s.api("POST", "/admin/api/pages/{id}/discard", s.apiPageDiscard, rbac.PermPageEdit)
	s.api("PUT", "/admin/api/pages/{id}/position", s.apiPagePosition, rbac.PermPageMove)
	s.api("POST", "/admin/api/pages/{id}/schedule", s.apiPageSchedule, rbac.PermPagePublish)
	s.api("POST", "/admin/api/pages/{id}/unschedule", s.apiPageUnschedule, rbac.PermPagePublish)
	s.api("DELETE", "/admin/api/pages/{id}", s.apiPageDelete, rbac.PermPageDelete)

	s.api("GET", "/admin/api/reviews", s.apiReviews, rbac.PermPageView)
	s.api("GET", "/admin/api/pages/{id}/reviews", s.apiPageReviews, rbac.PermPageView)
	s.api("POST", "/admin/api/pages/{id}/submit", s.apiPageSubmit, rbac.PermPageEdit)
	s.api("POST", "/admin/api/pages/{id}/withdraw", s.apiPageWithdraw, rbac.PermPageEdit)
	s.api("POST", "/admin/api/pages/{id}/approve", s.apiPageApprove, rbac.PermPageApprove)
	s.api("POST", "/admin/api/pages/{id}/send-back", s.apiPageSendBack, rbac.PermPageReject)

	// The permission depends on the action, so the handler checks it (see bulkPagePerms).
	s.api("POST", "/admin/api/pages/bulk", s.apiPagesBulk)

	s.api("POST", "/admin/api/pages/{id}/changes", s.apiChangedSince(s.pageHistory), rbac.PermPageView)
	s.api("GET", "/admin/api/pages/{id}/revisions", s.apiRevisions(s.pageHistory), rbac.PermPageView)
	s.api("GET", "/admin/api/pages/{id}/revisions/diff", s.apiRevisionDiff(s.pageHistory), rbac.PermPageView)
	s.api("POST", "/admin/api/pages/{id}/revisions/{revId}/restore", s.apiRevisionRestore(s.pageHistory), rbac.PermPageEdit)

	// The choosers read these lists too, so embedding needs the view permission.
	s.api("GET", "/admin/api/snippet-types", s.apiSnippetTypes, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}", s.apiSnippetList, rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/new", s.apiSnippetNewForm, rbac.PermSnippetCreate)
	s.api("POST", "/admin/api/snippets/{table}", s.apiSnippetNew, rbac.PermSnippetCreate)
	s.api("GET", "/admin/api/snippets/{table}/{id}", s.apiSnippetGet, rbac.PermSnippetView)
	s.api("PUT", "/admin/api/snippets/{table}/{id}", s.apiSnippetUpdate, rbac.PermSnippetEdit)
	s.api("DELETE", "/admin/api/snippets/{table}/{id}", s.apiSnippetDelete, rbac.PermSnippetDelete)
	s.api("GET", "/admin/api/snippets/{table}/{id}/uses", s.apiUses(""), rbac.PermSnippetView)

	s.api("POST", "/admin/api/snippets/{table}/{id}/changes", s.apiChangedSince(s.snippetHistory), rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions", s.apiRevisions(s.snippetHistory), rbac.PermSnippetView)
	s.api("GET", "/admin/api/snippets/{table}/{id}/revisions/diff", s.apiRevisionDiff(s.snippetHistory), rbac.PermSnippetView)
	s.api("POST", "/admin/api/snippets/{table}/{id}/revisions/{revId}/restore", s.apiRevisionRestore(s.snippetHistory), rbac.PermSnippetEdit)

	s.api("GET", "/admin/api/media", s.apiMediaList, rbac.PermMediaView)
	s.api("GET", "/admin/api/media/{id}", s.apiMediaGet, rbac.PermMediaView)
	s.api("POST", "/admin/api/media/upload", s.apiMediaUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/media/{id}", s.apiMediaUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/media/{id}", s.apiMediaDelete, rbac.PermMediaDelete)
	s.api("GET", "/admin/api/media/{id}/uses", s.apiUses("image"), rbac.PermMediaView)
	s.api("POST", "/admin/api/media/{id}/file", s.apiMediaReplace, rbac.PermMediaEdit, rbac.PermMediaUpload)
	s.api("GET", "/admin/api/media/{id}/former/{former}", s.apiFormerFile(trash.Image), rbac.PermMediaView)
	s.api("POST", "/admin/api/media/{id}/former/{former}/use", s.apiMediaUseFormer, rbac.PermMediaEdit, rbac.PermMediaUpload)

	s.api("GET", "/admin/api/documents", s.apiDocumentList, rbac.PermMediaView)
	s.api("GET", "/admin/api/documents/{id}", s.apiDocumentGet, rbac.PermMediaView)
	s.api("POST", "/admin/api/documents/upload", s.apiDocumentUpload, rbac.PermMediaUpload)
	s.api("PUT", "/admin/api/documents/{id}", s.apiDocumentUpdate, rbac.PermMediaEdit)
	s.api("DELETE", "/admin/api/documents/{id}", s.apiDocumentDelete, rbac.PermMediaDelete)
	s.api("GET", "/admin/api/documents/{id}/uses", s.apiUses("document"), rbac.PermMediaView)
	s.api("POST", "/admin/api/documents/{id}/file", s.apiDocumentReplace, rbac.PermMediaEdit, rbac.PermMediaUpload)
	s.api("GET", "/admin/api/documents/{id}/former/{former}", s.apiFormerFile(trash.Document), rbac.PermMediaView)
	s.api("POST", "/admin/api/documents/{id}/former/{former}/use", s.apiDocumentUseFormer, rbac.PermMediaEdit, rbac.PermMediaUpload)

	s.api("GET", "/admin/api/users", s.apiUsersList, rbac.PermUserView)
	s.api("GET", "/admin/api/users/new", s.apiUserNewForm, rbac.PermUserManage)
	s.api("POST", "/admin/api/users", s.apiUserNew, rbac.PermUserManage)
	// Everyone may open and edit their own profile, so these two handlers check access.
	s.api("GET", "/admin/api/users/{id}", s.apiUserGet)
	s.api("PUT", "/admin/api/users/{id}", s.apiUserUpdate)
	s.api("DELETE", "/admin/api/users/{id}", s.apiUserDelete, rbac.PermUserManage)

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

	// What is in the trash needs the permission to delete it, so these handlers check it.
	s.api("GET", "/admin/api/trash", s.apiTrashList)
	s.api("POST", "/admin/api/trash/empty", s.apiTrashEmpty)
	s.api("POST", "/admin/api/trash/{id}/restore", s.apiTrashRestore)
	s.api("DELETE", "/admin/api/trash/{id}", s.apiTrashDelete)

	s.api("GET", "/admin/api/audit", s.apiAuditList, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/actions", s.apiAuditActions, rbac.PermAuditView)
	s.api("GET", "/admin/api/audit/export.csv", s.apiAuditExport, rbac.PermAuditView)

	s.api("GET", "/admin/api/sites", s.apiSitesList, rbac.PermSettingsView)
	s.api("GET", "/admin/api/sites/new", s.apiSiteNewForm, rbac.PermSettingsEdit)
	s.api("POST", "/admin/api/sites", s.apiSiteNew, rbac.PermSettingsEdit)
	s.api("GET", "/admin/api/sites/{id}", s.apiSiteGet, rbac.PermSettingsView)
	s.api("PUT", "/admin/api/sites/{id}", s.apiSiteUpdate, rbac.PermSettingsEdit)
	s.api("DELETE", "/admin/api/sites/{id}", s.apiSiteDelete, rbac.PermSettingsEdit)

	if s.Redirects != nil {
		s.api("GET", "/admin/api/redirects", s.apiRedirectsList, rbac.PermSettingsView)
		s.api("GET", "/admin/api/redirects/new", s.apiRedirectNewForm, rbac.PermSettingsEdit)
		s.api("POST", "/admin/api/redirects", s.apiRedirectCreate, rbac.PermSettingsEdit)
		s.api("GET", "/admin/api/redirects/{id}", s.apiRedirectEditForm, rbac.PermSettingsView)
		s.api("PUT", "/admin/api/redirects/{id}", s.apiRedirectUpdate, rbac.PermSettingsEdit)
		s.api("DELETE", "/admin/api/redirects/{id}", s.apiRedirectDelete, rbac.PermSettingsEdit)
	}
}
