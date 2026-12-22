package rbac_test

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/internal/testutil"
)

// storeEnv is a role store on a fresh, seeded test database.
type storeEnv struct {
	db  *gorm.DB
	en  *rbac.Enforcer
	sto *rbac.Store
}

func setup(t *testing.T) *storeEnv {
	t.Helper()
	db := testutil.NewTestDB(t, &auth.User{})
	en := rbac.NewEnforcer()
	sto := rbac.NewStore(db, en)
	if err := sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	return &storeEnv{db: db, en: en, sto: sto}
}

func TestSplitPerm(t *testing.T) {
	obj, act := rbac.SplitPerm(rbac.PermPageCreate.Key())
	if obj != "page" || act != "create" {
		t.Errorf("SplitPerm = %q, %q", obj, act)
	}
}

func TestNoPoliciesWithoutStore(t *testing.T) {
	en := rbac.NewEnforcer()
	en.AssignRole("user:1", rbac.RoleAdmin)
	if en.HasPerm("user:1", rbac.PermPageCreate) {
		t.Error("admin has permissions without stored groups")
	}
}

func TestBuiltInRolesSeeded(t *testing.T) {
	env := setup(t)
	roles, err := env.sto.Roles()
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != len(rbac.RoleNames()) {
		t.Fatalf("seeded %d groups, want %d", len(roles), len(rbac.RoleNames()))
	}
	for _, r := range roles {
		if !r.IsBuiltIn {
			t.Errorf("seeded group %q is not marked built-in", r.Name)
		}
		if r.DisplayName == "" || r.Description == "" {
			t.Errorf("seeded group %q lacks a label or description: %+v", r.Name, r)
		}
		if len(r.Permissions) == 0 {
			t.Errorf("seeded group %q has no permissions", r.Name)
		}
	}

	if err := env.sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	again, err := env.sto.Roles()
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(roles) {
		t.Fatalf("reopening the store changed the groups: %d → %d", len(roles), len(again))
	}
}

func TestAdminFullAccess(t *testing.T) {
	env := setup(t)
	env.en.AssignRole("user:1", rbac.RoleAdmin)
	for _, perm := range rbac.AllPermissions() {
		if !env.en.HasPerm("user:1", perm) {
			t.Errorf("admin missing %q", perm)
		}
	}
}

func TestEditorScope(t *testing.T) {
	env := setup(t)
	env.en.AssignRole("user:2", rbac.RoleEditor)
	for _, want := range []rbac.Perm{
		rbac.PermPageCreate, rbac.PermPageEdit, rbac.PermPagePublish,
		rbac.PermPageUnpublish, rbac.PermPageDelete, rbac.PermSnippetCreate,
		rbac.PermMediaUpload,
	} {
		if !env.en.HasPerm("user:2", want) {
			t.Errorf("editor should have %q", want)
		}
	}
	for _, denied := range []rbac.Perm{
		rbac.PermUserManage, rbac.PermSettingsEdit, rbac.PermPageApprove,
		rbac.PermAuditView,
	} {
		if env.en.HasPerm("user:2", denied) {
			t.Errorf("editor should NOT have %q", denied)
		}
	}
}

func TestModeratorExtra(t *testing.T) {
	env := setup(t)
	env.en.AssignRole("user:3", rbac.RoleModerator)
	if !env.en.HasPerm("user:3", rbac.PermPageApprove) || !env.en.HasPerm("user:3", rbac.PermPageReject) {
		t.Error("moderator should approve/reject")
	}
	if env.en.HasPerm("user:3", rbac.PermUserManage) {
		t.Error("moderator should not manage users")
	}
}

func TestViewerReadOnly(t *testing.T) {
	env := setup(t)
	env.en.AssignRole("user:4", rbac.RoleViewer)
	for _, want := range []rbac.Perm{rbac.PermPageView, rbac.PermSnippetView, rbac.PermAuditView} {
		if !env.en.HasPerm("user:4", want) {
			t.Errorf("viewer should have %q", want)
		}
	}
	for _, denied := range []rbac.Perm{rbac.PermPageEdit, rbac.PermSnippetCreate, rbac.PermMediaUpload} {
		if env.en.HasPerm("user:4", denied) {
			t.Errorf("viewer should NOT have %q", denied)
		}
	}
}

func TestNoRoleNoAccess(t *testing.T) {
	env := setup(t)
	if env.en.HasPermission("stranger", "page", "create") {
		t.Error("unassigned user should have no access")
	}
	if len(env.en.RolesOf("stranger")) != 0 {
		t.Error("unassigned user has roles?")
	}
}

func TestCustomPolicy(t *testing.T) {
	env := setup(t)
	env.en.AddPolicy("user:9", "page", "publish")
	if !env.en.HasPerm("user:9", rbac.PermPagePublish) {
		t.Error("custom direct policy not effective")
	}
	if env.en.HasPerm("user:9", rbac.PermPageEdit) {
		t.Error("unrelated action should be denied")
	}

	env.en.SetRole("user:9", rbac.RoleViewer)
	env.en.SetRole("user:9", "")
	if !env.en.HasPerm("user:9", rbac.PermPagePublish) {
		t.Error("direct policy lost when the role was cleared")
	}
	if len(env.en.RolesOf("user:9")) != 0 {
		t.Errorf("RolesOf = %v, want none", env.en.RolesOf("user:9"))
	}
}

func TestCustomGroup(t *testing.T) {
	env := setup(t)
	if err := env.sto.CreateRole(rbac.Role{
		Name:        "publisher",
		DisplayName: "Publisher",
		Description: "Publishes what editors write.",
	}, []rbac.Perm{rbac.PermPageView, rbac.PermPagePublish}); err != nil {
		t.Fatal(err)
	}
	role, err := env.sto.Role("publisher")
	if err != nil {
		t.Fatal(err)
	}
	if role.Label() != "Publisher" || len(role.Permissions) != 2 {
		t.Fatalf("stored group = %+v", role)
	}
	env.en.AssignRole("user:10", "publisher")
	if !env.en.HasPerm("user:10", rbac.PermPagePublish) {
		t.Error("custom group policy not effective")
	}
	if env.en.HasPerm("user:10", rbac.PermPageEdit) {
		t.Error("custom group granted a permission it was not given")
	}
	roles := env.en.RolesOf("user:10")
	if len(roles) != 1 || roles[0] != "publisher" {
		t.Errorf("RolesOf = %v", roles)
	}
}

func TestGroupPermissionUpdateIsImmediate(t *testing.T) {
	env := setup(t)
	env.en.AssignRole("user:11", rbac.RoleEditor)
	if env.en.HasPerm("user:11", rbac.PermPageApprove) {
		t.Fatal("editor should not approve content yet")
	}
	if err := env.sto.UpdateRole(rbac.RoleEditor, rbac.Role{
		Name:        rbac.RoleEditor,
		DisplayName: "Editor",
		Description: "Editors, now with deletion.",
	}, []rbac.Perm{rbac.PermPageView, rbac.PermPageEdit, rbac.PermPageDelete}); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:11", rbac.PermPageDelete) {
		t.Error("granted permission did not reach the enforcer")
	}
	if env.en.HasPerm("user:11", rbac.PermPagePublish) {
		t.Error("revoked permission still granted")
	}
	if err := env.sto.Reload(); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:11", rbac.PermPageDelete) || env.en.HasPerm("user:11", rbac.PermPagePublish) {
		t.Error("stored permissions do not match what was saved")
	}
}

func TestGroupGuards(t *testing.T) {
	env := setup(t)

	if err := env.sto.DeleteRole(rbac.RoleViewer); err == nil {
		if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("deleted group still present: %v", err)
		}
	} else {
		t.Errorf("an unused group could not be deleted: %v", err)
	}

	if err := env.sto.CreateRole(rbac.Role{Name: "author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole("author"); err == nil {
		t.Error("group in use was deleted")
	}
	if err := env.db.Create(&auth.User{Email: "v@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleEditor}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole(rbac.RoleEditor); err == nil {
		t.Error("seeded group in use was deleted")
	}
	if err := env.db.Where("email = ?", "a@test.dev").Delete(&auth.User{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole("author"); err != nil {
		t.Fatalf("unused group not deleted: %v", err)
	}
	if _, err := env.sto.Role("author"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("group still present after delete: %v", err)
	}

	if err := env.sto.CreateRole(rbac.Role{Name: rbac.RoleAdmin}, nil); !errors.Is(err, rbac.ErrRoleExists) {
		t.Errorf("duplicate name accepted: %v", err)
	}
	for _, bad := range []string{"", "with space", "-leading", "1digit", "under_score!"} {
		if err := env.sto.CreateRole(rbac.Role{Name: bad}, nil); err == nil {
			t.Errorf("invalid name %q accepted", bad)
		}
	}
	if err := env.sto.CreateRole(rbac.Role{Name: "auditor"}, []rbac.Perm{rbac.PermAuditView, "wizard:cast"}); err != nil {
		t.Fatal(err)
	}
	aud, err := env.sto.Role("auditor")
	if err != nil {
		t.Fatal(err)
	}
	if len(aud.Permissions) != 1 || aud.Permissions[0] != rbac.PermAuditView {
		t.Errorf("stored permissions = %v", aud.Permissions)
	}
}

func TestUpgradeFromAPreSeededProject(t *testing.T) {
	db := testutil.NewTestDB(t, &auth.User{})
	// The old schema: no seed marker, and the editor and moderator defaults deleted.
	if err := db.AutoMigrate(&rbac.Role{}, &rbac.RolePermission{}); err != nil {
		t.Fatal(err)
	}
	roles := []rbac.Role{
		{Name: rbac.RoleAdmin, DisplayName: "Admin", Description: "Full access."},
		{Name: rbac.RoleViewer, DisplayName: "Viewer", Description: "Read-only access."},
		{Name: "content", DisplayName: "Content", Description: "The project's own group."},
	}
	if err := db.Create(&roles).Error; err != nil {
		t.Fatal(err)
	}
	// The viewer has its old default permissions, without admin:access.
	perms := make([]rbac.RolePermission, 0, 24)
	for _, p := range rbac.AllPermissions() {
		perms = append(perms, rbac.RolePermission{RoleName: rbac.RoleAdmin, Permission: p.Key()})
	}
	for _, p := range []rbac.Perm{rbac.PermPageView, rbac.PermSnippetView, rbac.PermMediaView, rbac.PermUserView, rbac.PermSettingsView, rbac.PermAuditView} {
		perms = append(perms, rbac.RolePermission{RoleName: rbac.RoleViewer, Permission: p.Key()})
	}
	perms = append(perms, rbac.RolePermission{RoleName: "content", Permission: rbac.PermPageEdit.Key()})
	if err := db.Create(&perms).Error; err != nil {
		t.Fatal(err)
	}

	en := rbac.NewEnforcer()
	sto := rbac.NewStore(db, en)
	if err := sto.EnsureStorage(); err != nil {
		t.Fatalf("opening an existing project failed: %v", err)
	}
	all, err := sto.Roles()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("groups after the upgrade = %d, want the 3 that existed: %+v", len(all), all)
	}
	admin, err := sto.Role(rbac.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if !admin.IsBuiltIn {
		t.Error("an untouched default group was not labelled as a default")
	}
	if len(admin.Permissions) != len(rbac.AllPermissions()) {
		t.Errorf("existing permissions were overwritten: %d of %d", len(admin.Permissions), len(rbac.AllPermissions()))
	}
	viewer, err := sto.Role(rbac.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if !viewer.IsBuiltIn {
		t.Error("an untouched default group was not labelled as a default")
	}
	// The 6 stored permissions, plus admin:access from the upgrade.
	if len(viewer.Permissions) != 7 {
		t.Errorf("existing permissions were changed: %v", viewer.Permissions)
	}
	content, err := sto.Role("content")
	if err != nil {
		t.Fatal(err)
	}
	if content.IsBuiltIn {
		t.Error("the project's own group was labelled as a default")
	}
	en.AssignRole("user:1", rbac.RoleAdmin)
	if !en.HasPerm("user:1", rbac.PermPageCreate) {
		t.Error("policies were not loaded from an existing project")
	}
	en.AssignRole("user:2", rbac.RoleViewer)
	if !en.HasPerm("user:2", rbac.PermPageView) || en.HasPerm("user:2", rbac.PermPageEdit) {
		t.Error("a stored matrix was not enforced as stored")
	}
	for _, gone := range []string{rbac.RoleEditor, rbac.RoleModerator} {
		if _, err := sto.Role(gone); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("the %q group, deleted before the upgrade, came back: %v", gone, err)
		}
	}
	if err := sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	if _, err := sto.Role(rbac.RoleEditor); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a deleted group came back after reopening the store: %v", err)
	}
}

func TestSeededGroupCanBeDeletedAndStaysDeleted(t *testing.T) {
	env := setup(t)

	viewer, err := env.sto.Role(rbac.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if !viewer.IsBuiltIn {
		t.Error("a seeded group is not marked as a default")
	}

	if err := env.sto.DeleteRole(rbac.RoleViewer); err != nil {
		t.Fatalf("seeded group not deleted: %v", err)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("group survived deletion: %v", err)
	}

	// A server restart runs the seeding path again.
	if err := env.sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Error("deleted default group came back after reopening the store")
	}
	editor, err := env.sto.Role(rbac.RoleEditor)
	if err != nil {
		t.Fatal(err)
	}
	if len(editor.Permissions) != 16 || !editor.IsBuiltIn {
		t.Errorf("editor after reopening = %+v", editor)
	}
	env.en.AssignRole("user:1", rbac.RoleEditor)
	if !env.en.HasPerm("user:1", rbac.PermPagePublish) {
		t.Error("policies were lost while reopening the store")
	}

	if err := env.sto.CreateRole(rbac.Role{Name: rbac.RoleViewer, DisplayName: "Read only"}, []rbac.Perm{rbac.PermPageView}); err != nil {
		t.Fatalf("deleted name cannot be reused: %v", err)
	}
	again, err := env.sto.Role(rbac.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if again.IsBuiltIn || len(again.Permissions) != 1 {
		t.Errorf("recreated group = %+v, want a plain group with one permission", again)
	}
}

func TestSeededGroupCanBeRenamed(t *testing.T) {
	env := setup(t)
	if err := env.sto.UpdateRole(rbac.RoleViewer, rbac.Role{
		Name:        "read_only",
		DisplayName: "Read only",
		Description: "Looks but does not touch.",
	}, []rbac.Perm{rbac.PermPageView}); err != nil {
		t.Fatalf("seeded group not renamed: %v", err)
	}
	role, err := env.sto.Role("read_only")
	if err != nil {
		t.Fatal(err)
	}
	if role.Label() != "Read only" || len(role.Permissions) != 1 {
		t.Errorf("renamed group = %+v", role)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Error("the old name still resolves")
	}
}

func TestGroupRenameMovesAccounts(t *testing.T) {
	env := setup(t)
	if err := env.sto.CreateRole(rbac.Role{Name: "author", DisplayName: "Author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	u := &auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}
	if err := env.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	env.en.SetRole(fmt.Sprintf("user:%d", u.ID), "author")
	if err := env.sto.UpdateRole("author", rbac.Role{Name: "writers", DisplayName: "Writers"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	var stored auth.User
	if err := env.db.First(&stored, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Role != "writers" {
		t.Errorf("account role after rename = %q, want writers", stored.Role)
	}
	if !env.en.HasPerm(fmt.Sprintf("user:%d", u.ID), rbac.PermPageCreate) {
		t.Error("renamed group lost its permission")
	}
	if _, err := env.sto.Role("author"); err == nil {
		t.Error("old group name still resolves")
	}
	if err := env.sto.CreateRole(rbac.Role{Name: "author"}, nil); err != nil {
		t.Errorf("old name cannot be reused: %v", err)
	}
}

func TestUserCounts(t *testing.T) {
	env := setup(t)
	for i, role := range []string{rbac.RoleEditor, rbac.RoleEditor, rbac.RoleViewer, ""} {
		u := &auth.User{Email: fmt.Sprintf("u%d@test.dev", i), PasswordHash: "x", IsActive: true, Role: role}
		if err := env.db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}
	counts, err := env.sto.UserCounts()
	if err != nil {
		t.Fatal(err)
	}
	if counts[rbac.RoleEditor] != 2 || counts[rbac.RoleViewer] != 1 {
		t.Errorf("user counts = %v", counts)
	}
	if _, has := counts[""]; has {
		t.Error("role-less accounts counted as a group")
	}
	n, err := env.sto.CountUsers(rbac.RoleEditor)
	if err != nil || n != 2 {
		t.Errorf("CountUsers = %d, %v", n, err)
	}
	assignments, err := env.sto.Assignments()
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 3 {
		t.Errorf("assignments = %v, want 3 accounts with a group", assignments)
	}
}

func TestPermissionCatalog(t *testing.T) {
	seen := map[string]bool{}
	sections := rbac.PermissionGroups()
	if len(sections) == 0 {
		t.Fatal("no sections registered")
	}
	for _, g := range sections {
		if g.Slug == "" || g.Label == "" || g.Description == "" {
			t.Errorf("catalog section without slug/label/description: %+v", g)
		}
		for _, p := range g.Permissions {
			if seen[p.Key] {
				t.Errorf("permission %q listed twice", p.Key)
			}
			seen[p.Key] = true
			if p.Label == "" {
				t.Errorf("permission %q has no label", p.Key)
			}
			if p.SectionSlug != g.Slug {
				t.Errorf("permission %q claims section %q but is listed under %q", p.Key, p.SectionSlug, g.Slug)
			}
			if rbac.PermissionLabel(p.Key) != p.Label {
				t.Errorf("PermissionLabel(%q) = %q, want %q", p.Key, rbac.PermissionLabel(p.Key), p.Label)
			}
			if !rbac.IsPermission(p.Key) {
				t.Errorf("IsPermission(%q) = false", p.Key)
			}
		}
	}
	for _, p := range rbac.AllPermissions() {
		if !seen[p.Key()] {
			t.Errorf("permission %q is missing from the catalog", p)
		}
	}
	if rbac.IsPermission("wizard:cast") || rbac.IsPermission("noseparator") {
		t.Error("unknown keys reported as permissions")
	}
	if got := rbac.PermissionGroupName(rbac.PermPagePublish.Key()); got != "Pages" {
		t.Errorf("PermissionGroupName = %q", got)
	}
}

func TestRegisterGroupsSection(t *testing.T) {
	products := rbac.RegisterGroupsSection("test_products", "Products", "Product screens.")
	view := products.Add("product:view", "See products.")
	publish := products.Add("product:publish", "Publish products.", "Puts a product live on the public site.")

	if view.Key() != "product:view" || publish.Key() != "product:publish" {
		t.Fatalf("Add returned %q, %q", view, publish)
	}
	if !rbac.IsPermission(publish.Key()) {
		t.Error("a registered permission is not accepted by IsPermission")
	}
	if got := rbac.PermissionLabel(publish.Key()); got != "Publish products." {
		t.Errorf("PermissionLabel = %q", got)
	}
	if got := rbac.PermissionGroupName(publish.Key()); got != "Products" {
		t.Errorf("PermissionGroupName = %q", got)
	}
	perm, ok := rbac.PermissionByKey(publish.Key())
	if !ok {
		t.Fatal("PermissionByKey does not know the permission")
	}
	if perm.Description != "Puts a product live on the public site." || perm.SectionSlug != "test_products" {
		t.Errorf("stored permission = %+v", perm)
	}

	groups := rbac.PermissionGroups()
	last := groups[len(groups)-1]
	if last.Slug != "test_products" || len(last.Permissions) != 2 {
		t.Fatalf("registered section = %+v", last)
	}
	if !contains(rbac.Keys(rbac.AllPermissions()), publish.Key()) {
		t.Error("a registered permission is missing from AllPermissions")
	}

	env := setup(t)
	if err := env.sto.CreateRole(rbac.Role{Name: "product_manager"}, []rbac.Perm{view, publish}); err != nil {
		t.Fatal(err)
	}
	stored, err := env.sto.Role("product_manager")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Permissions) != 2 {
		t.Fatalf("stored permissions = %v: a registered key was dropped", stored.Permissions)
	}
	env.en.AssignRole("user:7", "product_manager")
	if !env.en.HasPerm("user:7", publish) {
		t.Error("a registered permission is not enforced")
	}
	if env.en.HasPerm("user:7", rbac.PermPagePublish) {
		t.Error("the group granted something it was not given")
	}

	assertPanics(t, "duplicate section", func() { rbac.RegisterGroupsSection("test_products", "Again", "") })
	assertPanics(t, "duplicate key", func() { products.Add(publish.Key(), "Again") })
	assertPanics(t, "key without an action", func() { products.Add("product", "No action") })
	assertPanics(t, "permission without a label", func() { products.Add("product:delete", "") })
	assertPanics(t, "section without a slug", func() { rbac.RegisterGroupsSection("", "No slug", "") })
}

func assertPanics(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", what)
		}
	}()
	fn()
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestRoleNameValidation(t *testing.T) {
	if msg := rbac.ValidateRoleName("content_editor"); msg != "" {
		t.Errorf("valid name rejected: %s", msg)
	}
	if msg := rbac.ValidateRoleName("Content Editor"); msg == "" {
		t.Error("invalid name accepted")
	}
	if msg := rbac.ValidateRoleName(""); msg == "" {
		t.Error("empty name accepted")
	}
	long := ""
	for i := 0; i < rbac.MaxRoleNameLength+1; i++ {
		long += "a"
	}
	if msg := rbac.ValidateRoleName(long); msg == "" {
		t.Error("over-long name accepted")
	}
	if got := rbac.NormalizeRoleName("  Editor  "); got != "editor" {
		t.Errorf("NormalizeRoleName = %q", got)
	}
}
