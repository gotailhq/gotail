package rbac

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gotail.org/internal/refusal"
)

// Built-in role names: the groups seeded on the first run. After that they are ordinary
// groups, which can be changed, renamed or deleted.
const (
	RoleAdmin     = "admin"
	RoleEditor    = "editor"
	RoleModerator = "moderator"
	RoleViewer    = "viewer"
)

// ErrRoleExists is returned when a group name is already taken.
var ErrRoleExists = refusal.Taken("name", "Another group already uses that identifier.")

// Role is a group: a named set of permissions that accounts can be assigned to.
//
//	db.Create(&rbac.Role{Name: "press", DisplayName: "Press", Permissions: []rbac.Perm{rbac.PermAdminAccess, rbac.PermPageView}})
//
// First and Find read it with its permissions, Save stores them, and a change counts from the next request on. Its name is its key, so
// it gets another one with db.Model(&press).Update("name", "news-desk"), and its accounts move along.
type Role struct {
	Name string `gorm:"primarykey" json:"name"`
	// DisplayName is the group's label in the admin; it falls back to Name.
	DisplayName string `json:"display_name"`
	// Description is shown in the groups list and in the group picker of an account.
	Description string `json:"description"`
	// IsBuiltIn marks a group that GoTail seeded. It restricts nothing.
	IsBuiltIn   bool      `gorm:"not null;default:false" json:"is_built_in"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Permissions []Perm    `gorm:"-" json:"permissions"` // in a table of their own, see RolePermission. GORM passes over them in Attrs and Assign.

	Hook roleHook `gorm:"-" json:"-"` // lets GoTail store the permissions, and check them
}

// TableName pins the table name.
func (Role) TableName() string { return "gotail_roles" }

// Label is the group's display label, falling back to its name.
func (r Role) Label() string {
	if strings.TrimSpace(r.DisplayName) != "" {
		return r.DisplayName
	}
	return r.Name
}

// RolePermission grants one permission to one group.
type RolePermission struct {
	RoleName   string    `gorm:"primaryKey" json:"role_name"`
	Permission string    `gorm:"primaryKey" json:"permission"`
	CreatedAt  time.Time `json:"created_at"`
}

// TableName pins the table name.
func (RolePermission) TableName() string { return "gotail_role_permissions" }

var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

const MaxRoleNameLength = 50

// NormalizeRoleName lowercases and trims a group name.
func NormalizeRoleName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ValidateRoleName returns what is wrong with a normalized group name, or "".
func ValidateRoleName(name string) string {
	switch {
	case name == "":
		return "Identifier is required."
	case len(name) > MaxRoleNameLength:
		return fmt.Sprintf("The identifier must be at most %d characters.", MaxRoleNameLength)
	case !roleNamePattern.MatchString(name):
		return "The identifier must start with a letter and may contain lowercase letters, digits, dashes and underscores."
	case name == "new": // the address of the form for a new group
		return "The identifier “new” is reserved."
	}
	return ""
}

// builtInRoles describes the groups seeded into a fresh store.
func builtInRoles(pages bool) []Role {
	editor, viewer := "Looks after content, images and documents.", "Read-only access to content, media and settings."
	if pages {
		editor, viewer = "Writes pages and submits them for a review. Looks after snippets, images and documents.", "Read-only access to pages, snippets, media and settings."
	}
	roles := []Role{
		{
			Name:        RoleAdmin,
			DisplayName: "Admin",
			Description: "Full access through permissions, including users and settings.",
			IsBuiltIn:   true,
			Permissions: AllPermissions(),
		},
		{
			Name:        RoleEditor,
			DisplayName: "Editor",
			Description: editor,
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermPageCreate, PermPageEdit, PermPageDelete, PermPageMove,
				PermSnippetView, PermSnippetCreate, PermSnippetEdit, PermSnippetDelete,
				PermMediaView, PermMediaUpload, PermMediaEdit, PermMediaDelete,
			},
		},
		{
			Name:        RoleModerator,
			DisplayName: "Moderator",
			Description: "Everything an Editor may do. Also reviews and publishes pages, and takes them offline.",
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermPageCreate, PermPageEdit, PermPagePublish,
				PermPageUnpublish, PermPageDelete, PermPageMove, PermPageApprove, PermPageReject,
				PermSnippetView, PermSnippetCreate, PermSnippetEdit, PermSnippetDelete,
				PermMediaView, PermMediaUpload, PermMediaEdit, PermMediaDelete,
			},
		},
		{
			Name:        RoleViewer,
			DisplayName: "Viewer",
			Description: viewer,
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermSnippetView, PermMediaView,
				PermUserView, PermSettingsView, PermAuditView,
			},
		},
	}
	return slices.DeleteFunc(roles, func(r Role) bool { return r.Name == RoleModerator && !pages })
}
