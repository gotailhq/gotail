// Package rbac implements role-based access control with Casbin.
// Policies are in-memory; the enforcer is rebuilt from the
// built-in role matrix on startup, and custom roles/policies can be added at
// runtime.
package rbac

import "strings"

// Permission constants. Format: "object:action".
const (
	PermPageCreate    = "page:create"
	PermPageEdit      = "page:edit"
	PermPagePublish   = "page:publish"
	PermPageUnpublish = "page:unpublish"
	PermPageDelete    = "page:delete"
	PermPageMove      = "page:move"
	PermPageView      = "page:view"
	PermPageApprove   = "page:approve"
	PermPageReject    = "page:reject"

	PermSnippetCreate = "snippet:create"
	PermSnippetEdit   = "snippet:edit"
	PermSnippetDelete = "snippet:delete"
	PermSnippetView   = "snippet:view"

	PermMediaUpload = "media:upload"
	PermMediaEdit   = "media:edit"
	PermMediaDelete = "media:delete"
	PermMediaView   = "media:view"

	PermUserManage   = "user:manage"
	PermUserView     = "user:view"

	PermSettingsEdit  = "settings:edit"
	PermSettingsView  = "settings:view"

	PermAuditView = "audit:view"
)

// AllPermissions lists every permission constant.
var AllPermissions = []string{
	PermPageCreate, PermPageEdit, PermPagePublish, PermPageUnpublish,
	PermPageDelete, PermPageMove, PermPageView, PermPageApprove, PermPageReject,
	PermSnippetCreate, PermSnippetEdit, PermSnippetDelete, PermSnippetView,
	PermMediaUpload, PermMediaEdit, PermMediaDelete, PermMediaView,
	PermUserManage, PermUserView,
	PermSettingsEdit, PermSettingsView,
	PermAuditView,
}

// SplitPerm splits a permission constant like "page:create" into ("page",
// "create") for use with the Casbin (obj, act) request shape.
func SplitPerm(perm string) (obj, act string) {
	i := strings.IndexByte(perm, ':')
	if i < 0 {
		return perm, ""
	}
	return perm[:i], perm[i+1:]
}
