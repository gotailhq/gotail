package rbac

import (
	"fmt"

	casbin "github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"
)

// Model is the Casbin RBAC model.
const Model = `
[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act

[role_definition]
g = _, _

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = g(r.sub, p.sub) && keyMatch(r.obj, p.obj) && r.act == p.act
`

// Built-in role names.
const (
	RoleAdmin     = "admin"
	RoleEditor    = "editor"
	RoleModerator = "moderator"
	RoleViewer    = "viewer"
)

// RoleNames returns the built-in roles in assignment order, from least to most
// privileged. admin is included: it grants every permission through policies,
// which is what a user without the superuser flag needs for full access.
func RoleNames() []string {
	return []string{RoleViewer, RoleEditor, RoleModerator, RoleAdmin}
}

// IsRole reports whether name is a built-in role.
func IsRole(name string) bool {
	for _, r := range RoleNames() {
		if r == name {
			return true
		}
	}
	return false
}

// RoleDescription is the one-line explanation shown next to a role in the admin
// (the role picker uses it as the option label).
func RoleDescription(role string) string {
	switch role {
	case RoleAdmin:
		return "full access through permissions, including users and settings"
	case RoleEditor:
		return "create, edit, publish and delete content; no user or site settings"
	case RoleModerator:
		return "everything an editor can do, plus approving submitted content"
	case RoleViewer:
		return "read-only access to pages, snippets, media and settings"
	default:
		return ""
	}
}

// rolePolicies maps each built-in role to its (obj, act) permission pairs:
//
//   - admin:     full access to everything.
//   - editor:    create/edit/publish/unpublish/delete content; no users or settings.
//   - moderator: everything an editor can do plus approve/reject page content.
//   - viewer:    read-only access to the admin.
func rolePolicies() map[string][][2]string {
	return map[string][][2]string{
		RoleAdmin: allPairs(),
		RoleEditor: pairs(
			[]string{"page", "create", "edit", "publish", "unpublish", "delete", "move", "view"},
			[]string{"snippet", "create", "edit", "delete", "view"},
			[]string{"media", "upload", "edit", "delete", "view"},
		),
		RoleModerator: pairs(
			[]string{"page", "create", "edit", "publish", "unpublish", "delete", "move", "view", "approve", "reject"},
			[]string{"snippet", "create", "edit", "delete", "view"},
			[]string{"media", "upload", "edit", "delete", "view"},
		),
		RoleViewer: pairs(
			[]string{"page", "view"},
			[]string{"snippet", "view"},
			[]string{"media", "view"},
			[]string{"user", "view"},
			[]string{"settings", "view"},
			[]string{"audit", "view"},
		),
	}
}

// allPairs grants every permission constant to the role.
func allPairs() [][2]string {
	out := make([][2]string, 0, len(AllPermissions))
	for _, p := range AllPermissions {
		obj, act := SplitPerm(p)
		out = append(out, [2]string{obj, act})
	}
	return out
}

// pairs flattens (object, actions...) groups into (obj, act) pairs. Each group
// starts with the object name followed by its allowed actions.
func pairs(groups ...[]string) [][2]string {
	var out [][2]string
	for _, g := range groups {
		obj := g[0]
		for _, act := range g[1:] {
			out = append(out, [2]string{obj, act})
		}
	}
	return out
}

// Enforcer wraps a Casbin enforcer loaded with the RBAC model and the
// built-in role policies. It is safe for concurrent use (Casbin guards its
// policy stores internally).
type Enforcer struct {
	e *casbin.Enforcer
}

// NewEnforcer builds an in-memory enforcer with the built-in role matrix.
func NewEnforcer() (*Enforcer, error) {
	m, err := model.NewModelFromString(Model)
	if err != nil {
		return nil, fmt.Errorf("rbac: loading model: %w", err)
	}
	e, err := casbin.NewEnforcer(m)
	if err != nil {
		return nil, fmt.Errorf("rbac: creating enforcer: %w", err)
	}
	for role, ps := range rolePolicies() {
		for _, p := range ps {
			if _, err := e.AddPolicy(role, p[0], p[1]); err != nil {
				return nil, fmt.Errorf("rbac: adding policy for %s: %w", role, err)
			}
		}
	}
	return &Enforcer{e: e}, nil
}

// AssignRole links a user id to a role (Casbin g rule).
func (en *Enforcer) AssignRole(userID, role string) error {
	if _, err := en.e.AddRoleForUser(userID, role); err != nil {
		return fmt.Errorf("rbac: assigning role %q to %q: %w", role, userID, err)
	}
	return nil
}

// HasPermission reports whether userID may perform act on obj.
func (en *Enforcer) HasPermission(userID, obj, act string) bool {
	ok, err := en.e.Enforce(userID, obj, act)
	return err == nil && ok
}

// HasPerm is a convenience taking a permission constant like "page:create".
func (en *Enforcer) HasPerm(userID, perm string) bool {
	obj, act := SplitPerm(perm)
	return en.HasPermission(userID, obj, act)
}

// RolesOf returns the roles assigned to userID.
func (en *Enforcer) RolesOf(userID string) []string {
	roles, err := en.e.GetRolesForUser(userID)
	if err != nil {
		return nil
	}
	return roles
}

// AddPolicy adds a custom policy row (custom roles defined via Casbin
// policies). The subject may be a role or a user id directly.
func (en *Enforcer) AddPolicy(sub, obj, act string) error {
	if _, err := en.e.AddPolicy(sub, obj, act); err != nil {
		return fmt.Errorf("rbac: adding policy: %w", err)
	}
	return nil
}

// RemoveRole unlinks a user from a role (removes the g rule).
func (en *Enforcer) RemoveRole(userID, role string) error {
	if _, err := en.e.RemoveGroupingPolicy(userID, role); err != nil {
		return fmt.Errorf("rbac: removing role %q from %q: %w", role, userID, err)
	}
	return nil
}

// SetRole makes role the user's only role, clearing anything assigned before.
// An empty role revokes every role the user holds.
func (en *Enforcer) SetRole(userID, role string) error {
	for _, existing := range en.RolesOf(userID) {
		if err := en.RemoveRole(userID, existing); err != nil {
			return err
		}
	}
	if role == "" {
		return nil
	}
	return en.AssignRole(userID, role)
}
