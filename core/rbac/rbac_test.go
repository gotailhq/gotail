package rbac_test

import (
	"testing"

	"github.com/gotailhq/gotails/core/rbac"
)

func setup(t *testing.T) *rbac.Enforcer {
	t.Helper()
	en, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	return en
}

func TestSplitPerm(t *testing.T) {
	obj, act := rbac.SplitPerm(rbac.PermPageCreate)
	if obj != "page" || act != "create" {
		t.Errorf("SplitPerm = %q, %q", obj, act)
	}
}

func TestAdminFullAccess(t *testing.T) {
	en := setup(t)
	if err := en.AssignRole("user:1", rbac.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	for _, perm := range rbac.AllPermissions {
		if !en.HasPerm("user:1", perm) {
			t.Errorf("admin missing %q", perm)
		}
	}
}

func TestEditorScope(t *testing.T) {
	en := setup(t)
	if err := en.AssignRole("user:2", rbac.RoleEditor); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		rbac.PermPageCreate, rbac.PermPageEdit, rbac.PermPagePublish,
		rbac.PermPageUnpublish, rbac.PermPageDelete, rbac.PermSnippetCreate,
		rbac.PermMediaUpload,
	} {
		if !en.HasPerm("user:2", want) {
			t.Errorf("editor should have %q", want)
		}
	}
	for _, denied := range []string{
		rbac.PermUserManage, rbac.PermSettingsEdit, rbac.PermPageApprove,
		rbac.PermAuditView,
	} {
		if en.HasPerm("user:2", denied) {
			t.Errorf("editor should NOT have %q", denied)
		}
	}
}

func TestModeratorExtra(t *testing.T) {
	en := setup(t)
	if err := en.AssignRole("user:3", rbac.RoleModerator); err != nil {
		t.Fatal(err)
	}
	if !en.HasPerm("user:3", rbac.PermPageApprove) || !en.HasPerm("user:3", rbac.PermPageReject) {
		t.Error("moderator should approve/reject")
	}
	if en.HasPerm("user:3", rbac.PermUserManage) {
		t.Error("moderator should not manage users")
	}
}

func TestViewerReadOnly(t *testing.T) {
	en := setup(t)
	if err := en.AssignRole("user:4", rbac.RoleViewer); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{rbac.PermPageView, rbac.PermSnippetView, rbac.PermAuditView} {
		if !en.HasPerm("user:4", want) {
			t.Errorf("viewer should have %q", want)
		}
	}
	for _, denied := range []string{rbac.PermPageEdit, rbac.PermSnippetCreate, rbac.PermMediaUpload} {
		if en.HasPerm("user:4", denied) {
			t.Errorf("viewer should NOT have %q", denied)
		}
	}
}

func TestNoRoleNoAccess(t *testing.T) {
	en := setup(t)
	if en.HasPermission("stranger", "page", "create") {
		t.Error("unassigned user should have no access")
	}
	if len(en.RolesOf("stranger")) != 0 {
		t.Error("unassigned user has roles?")
	}
}

func TestCustomPolicy(t *testing.T) {
	en := setup(t)
	// Direct per-user policy (no role link needed).
	if err := en.AddPolicy("user:9", "page", "publish"); err != nil {
		t.Fatal(err)
	}
	if !en.HasPerm("user:9", rbac.PermPagePublish) {
		t.Error("custom direct policy not effective")
	}
	if en.HasPerm("user:9", rbac.PermPageEdit) {
		t.Error("unrelated action should be denied")
	}

	// Custom role.
	if err := en.AddPolicy("publisher", "page", "publish"); err != nil {
		t.Fatal(err)
	}
	if err := en.AssignRole("user:10", "publisher"); err != nil {
		t.Fatal(err)
	}
	if !en.HasPerm("user:10", rbac.PermPagePublish) {
		t.Error("custom role policy not effective")
	}
	roles := en.RolesOf("user:10")
	if len(roles) != 1 || roles[0] != "publisher" {
		t.Errorf("RolesOf = %v", roles)
	}

	// RemoveRole revokes access.
	if err := en.RemoveRole("user:10", "publisher"); err != nil {
		t.Fatal(err)
	}
	if en.HasPerm("user:10", rbac.PermPagePublish) {
		t.Error("removed role still grants access")
	}
}
