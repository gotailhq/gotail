package rbac_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// TestPermAllows covers the question a project's own code asks: does this
// permission allow this account? The rules are the stored groups, consulted
// through the enforcer the admin installed with SetDefault.
func TestPermAllows(t *testing.T) {
	env := setup(t)
	rbac.SetDefault(env.en) // what admin.NewServer does at startup
	t.Cleanup(func() { rbac.SetDefault(nil) })

	if err := env.sto.CreateRole(rbac.Role{Name: "reporters", DisplayName: "Reporters"}, []rbac.Perm{rbac.PermAuditView}); err != nil {
		t.Fatal(err)
	}
	member := &auth.User{Email: "member@test.dev", PasswordHash: "x", IsActive: true, Role: "reporters"}
	outsider := &auth.User{Email: "outsider@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleViewer}
	superuser := &auth.User{Email: "root@test.dev", PasswordHash: "x", IsActive: true, IsSuperuser: true} // no group at all
	for _, u := range []*auth.User{member, outsider, superuser} {
		if err := env.db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}
	// The account's group has to be mirrored into the enforcer, exactly as the
	// admin does when an account is saved.
	if err := env.en.SetRole(rbac.UserKey(member.ID), member.Role); err != nil {
		t.Fatal(err)
	}
	if err := env.en.SetRole(rbac.UserKey(outsider.ID), outsider.Role); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		perm rbac.Perm
		user *auth.User
		want bool
	}{
		{"granted to the account's group", rbac.PermAuditView, member, true},
		{"not granted to that group", rbac.PermPageEdit, member, false},
		// The viewer group reads the audit log, so pick something it lacks.
		{"granted to another group only", rbac.PermPageEdit, outsider, false},
		{"held by that other group", rbac.PermAuditView, outsider, true},
		{"superuser without any group", rbac.PermPageEdit, superuser, true},
		{"no account", rbac.PermPageEdit, nil, false},
	} {
		if got := tc.perm.Allows(tc.user); got != tc.want {
			t.Errorf("%s: %s.Allows(%v) = %v, want %v", tc.name, tc.perm, userEmail(tc.user), got, tc.want)
		}
	}

	// Editing the group changes the answer on the next check, with no restart
	// and no reload on the caller's side: the rules live in the enforcer.
	if err := env.sto.UpdateRole("reporters", rbac.Role{Name: "reporters", DisplayName: "Reporters"}, nil); err != nil {
		t.Fatal(err)
	}
	if rbac.PermAuditView.Allows(member) {
		t.Error("a revoked permission is still granted")
	}
}

// TestPermAllowsFailsClosed: without an installed enforcer nothing is granted
// from the rules — but the superuser flag is the account's access, not a rule,
// so it still passes.
func TestPermAllowsFailsClosed(t *testing.T) {
	rbac.SetDefault(nil)
	t.Cleanup(func() { rbac.SetDefault(nil) })

	if rbac.PermPageView.Allows(&auth.User{ID: 1, Role: rbac.RoleAdmin, IsActive: true}) {
		t.Error("a group's permission passed without any enforcer installed")
	}
	if !rbac.PermPageView.Allows(&auth.User{ID: 2, IsSuperuser: true}) {
		t.Error("a superuser was refused")
	}
}

// TestUserKeyAndPermConversions pins the string forms used at the boundaries.
func TestUserKeyAndPermConversions(t *testing.T) {
	if got := rbac.UserKey(42); got != "user:42" {
		t.Errorf("UserKey(42) = %q", got)
	}
	perms := rbac.Perms([]string{" page:view ", "media:upload", "wizard:cast"})
	if len(perms) != 3 || perms[0] != rbac.PermPageView {
		t.Errorf("Perms = %v", perms)
	}
	if got := rbac.Keys(perms); got[0] != "page:view" || got[1] != "media:upload" {
		t.Errorf("Keys = %v", got)
	}
	if rbac.PermPageView.Key() != "page:view" || rbac.PermPageView.String() != "page:view" {
		t.Errorf("Key/String = %q/%q", rbac.PermPageView.Key(), rbac.PermPageView.String())
	}
}

func userEmail(u *auth.User) string {
	if u == nil {
		return "<nil>"
	}
	return u.Email
}
