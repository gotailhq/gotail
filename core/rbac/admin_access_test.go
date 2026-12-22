package rbac_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

func TestAdminAccessSeededAndBackfilled(t *testing.T) {
	env := setup(t)

	for _, name := range rbac.RoleNames() {
		role, err := env.sto.Role(name)
		if err != nil {
			t.Fatal(err)
		}
		if !grantsAdminAccess(role.Permissions) {
			t.Errorf("seeded group %q cannot use the admin: %v", name, rbac.Keys(role.Permissions))
		}
	}

	// A group from before the permission existed, with no marker of the backfill.
	if err := env.sto.CreateRole(rbac.Role{Name: "legacy", DisplayName: "Legacy"}, []rbac.Perm{rbac.PermPageView}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Exec("DELETE FROM role_seed_state WHERE name = ?", "admin-access").Error; err != nil {
		t.Fatal(err)
	}

	if err := env.sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	role, err := env.sto.Role("legacy")
	if err != nil {
		t.Fatal(err)
	}
	if !grantsAdminAccess(role.Permissions) {
		t.Errorf("the backfill did not grant admin access: %v", rbac.Keys(role.Permissions))
	}

	// The backfill runs once, so taking the permission away sticks.
	if err := env.sto.UpdateRole("legacy", rbac.Role{Name: "legacy", DisplayName: "Legacy"}, []rbac.Perm{rbac.PermPageView}); err != nil {
		t.Fatal(err)
	}
	if err := env.sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	role, err = env.sto.Role("legacy")
	if err != nil {
		t.Fatal(err)
	}
	if grantsAdminAccess(role.Permissions) {
		t.Error("the backfill granted admin access a second time")
	}
}

func grantsAdminAccess(perms []rbac.Perm) bool {
	for _, p := range perms {
		if p == rbac.PermAdminAccess {
			return true
		}
	}
	return false
}
