package rbac_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

// TestAdminAccessSeededAndBackfilled covers the permission that decides whether
// a group may use the admin at all: the seeded groups hold it, and a group that
// predates the permission gains it exactly once, so an upgrade locks nobody out
// while turning it off for a group still sticks.
func TestAdminAccessSeededAndBackfilled(t *testing.T) {
	env := setup(t)

	// A fresh store: every seeded group may use the admin.
	for _, name := range rbac.RoleNames() {
		role, err := env.sto.Role(name)
		if err != nil {
			t.Fatal(err)
		}
		if !grantsAdminAccess(role.Permissions) {
			t.Errorf("seeded group %q cannot use the admin: %v", name, rbac.Keys(role.Permissions))
		}
	}

	// A project from before the permission existed: a group without it, and no
	// marker recording that the backfill ran.
	if err := env.sto.CreateRole(rbac.Role{Name: "legacy", DisplayName: "Legacy"}, []rbac.Perm{rbac.PermPageView}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Exec("DELETE FROM role_seed_state WHERE name = ?", "admin-access").Error; err != nil {
		t.Fatal(err)
	}

	// Opening the store again grants it: the upgrade does not take the admin
	// away from a group that had it all along.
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

	// The backfill is once only: taking it off for the group is the project's
	// decision and survives a restart.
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

// grantsAdminAccess reports whether a stored permission list holds the
// admin-access permission.
func grantsAdminAccess(perms []rbac.Perm) bool {
	for _, p := range perms {
		if p == rbac.PermAdminAccess {
			return true
		}
	}
	return false
}
