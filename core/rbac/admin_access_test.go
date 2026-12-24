package rbac_test

import (
	"slices"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

func TestDefaultGroupsCanUseTheAdmin(t *testing.T) {
	env := setup(t)
	for _, name := range []string{rbac.RoleViewer, rbac.RoleEditor, rbac.RoleModerator, rbac.RoleAdmin} {
		role, err := env.sto.Role(name)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(role.Permissions, rbac.PermAdminAccess) {
			t.Errorf("the group %q cannot use the admin: %v", name, role.Permissions)
		}
	}
}
