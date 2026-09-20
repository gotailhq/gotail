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

// storeEnv is a role store on a fresh test database, migrated and seeded
// exactly the way the admin server opens it at startup.
type storeEnv struct {
	db  *gorm.DB
	en  *rbac.Enforcer
	sto *rbac.Store
}

func setup(t *testing.T) *storeEnv {
	t.Helper()
	db := testutil.NewTestDB(t, &auth.User{})
	en, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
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

// TestNoPoliciesWithoutStore: the enforcer starts empty, so a project that
// never opens a role store grants nothing.
func TestNoPoliciesWithoutStore(t *testing.T) {
	en, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	if err := en.AssignRole("user:1", rbac.RoleAdmin); err != nil {
		t.Fatal(err)
	}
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

	// Seeding is idempotent: reopening the store keeps the rows as they are.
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
	if err := env.en.AssignRole("user:1", rbac.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	for _, perm := range rbac.AllPermissions() {
		if !env.en.HasPerm("user:1", perm) {
			t.Errorf("admin missing %q", perm)
		}
	}
}

func TestEditorScope(t *testing.T) {
	env := setup(t)
	if err := env.en.AssignRole("user:2", rbac.RoleEditor); err != nil {
		t.Fatal(err)
	}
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
	if err := env.en.AssignRole("user:3", rbac.RoleModerator); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:3", rbac.PermPageApprove) || !env.en.HasPerm("user:3", rbac.PermPageReject) {
		t.Error("moderator should approve/reject")
	}
	if env.en.HasPerm("user:3", rbac.PermUserManage) {
		t.Error("moderator should not manage users")
	}
}

func TestViewerReadOnly(t *testing.T) {
	env := setup(t)
	if err := env.en.AssignRole("user:4", rbac.RoleViewer); err != nil {
		t.Fatal(err)
	}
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
	// Direct per-user policy (no role link needed).
	if err := env.en.AddPolicy("user:9", "page", "publish"); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:9", rbac.PermPagePublish) {
		t.Error("custom direct policy not effective")
	}
	if env.en.HasPerm("user:9", rbac.PermPageEdit) {
		t.Error("unrelated action should be denied")
	}

	// A direct policy survives role changes: it is not stored as a role link.
	if err := env.en.SetRole("user:9", rbac.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if err := env.en.SetRole("user:9", ""); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:9", rbac.PermPagePublish) {
		t.Error("direct policy lost when the role was cleared")
	}
	if len(env.en.RolesOf("user:9")) != 0 {
		t.Errorf("RolesOf = %v, want none", env.en.RolesOf("user:9"))
	}
}

// TestCustomGroup covers a group created the way the admin creates one: a row
// plus its permission rows, which is all the enforcer needs.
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
	if err := env.en.AssignRole("user:10", "publisher"); err != nil {
		t.Fatal(err)
	}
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

// TestGroupPermissionUpdateIsImmediate: editing a group's matrix changes what
// its members may do on the next check, without restarting anything.
func TestGroupPermissionUpdateIsImmediate(t *testing.T) {
	env := setup(t)
	if err := env.en.AssignRole("user:11", rbac.RoleEditor); err != nil {
		t.Fatal(err)
	}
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
	// The edit persists across a reload (i.e. a server restart).
	if err := env.sto.Reload(); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:11", rbac.PermPageDelete) || env.en.HasPerm("user:11", rbac.PermPagePublish) {
		t.Error("stored permissions do not match what was saved")
	}
}

// TestGroupGuards covers the rules that keep a project from locking itself out
// and from silently dropping access: a group in use cannot be deleted, and
// unknown permission keys are dropped.
//
// A group goTail seeded is guarded only by the accounts holding it: a project
// with no use for the default groups can rename or delete them, which the two
// tests below this one cover.
func TestGroupGuards(t *testing.T) {
	env := setup(t)

	if err := env.sto.DeleteRole(rbac.RoleViewer); err == nil {
		// The viewer group holds no accounts in this fixture, so deleting it is
		// allowed — and then it is gone.
		if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("deleted group still present: %v", err)
		}
	} else {
		t.Errorf("an unused group could not be deleted: %v", err)
	}

	// A custom group that accounts still hold cannot be deleted.
	if err := env.sto.CreateRole(rbac.Role{Name: "author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole("author"); err == nil {
		t.Error("group in use was deleted")
	}
	// The same guard protects the groups goTail seeded.
	if err := env.db.Create(&auth.User{Email: "v@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleEditor}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole(rbac.RoleEditor); err == nil {
		t.Error("seeded group in use was deleted")
	}
	// The account is removed from the group, then the group goes.
	if err := env.db.Where("email = ?", "a@test.dev").Delete(&auth.User{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.sto.DeleteRole("author"); err != nil {
		t.Fatalf("unused group not deleted: %v", err)
	}
	if _, err := env.sto.Role("author"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("group still present after delete: %v", err)
	}

	// A duplicate name is refused.
	if err := env.sto.CreateRole(rbac.Role{Name: rbac.RoleAdmin}, nil); !errors.Is(err, rbac.ErrRoleExists) {
		t.Errorf("duplicate name accepted: %v", err)
	}
	// Names are validated (after normalization: "Upper" is stored as "upper").
	for _, bad := range []string{"", "with space", "-leading", "1digit", "under_score!"} {
		if err := env.sto.CreateRole(rbac.Role{Name: bad}, nil); err == nil {
			t.Errorf("invalid name %q accepted", bad)
		}
	}
	// Unknown permission keys are dropped instead of being stored.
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

// TestUpgradeFromAPreSeededProject covers a project whose groups table predates
// the seed marker: it must not be seeded again (the rows are the project's,
// possibly with a group deleted on purpose), and its untouched defaults are
// still labelled as defaults.
func TestUpgradeFromAPreSeededProject(t *testing.T) {
	db := testutil.NewTestDB(t, &auth.User{})
	// The old schema: groups and permissions, no seed marker, two of the
	// defaults as an earlier version wrote them and one already deleted.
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
	// Admin and viewer still carry exactly the default matrices; "content" is
	// the project's own, and the editor/moderator defaults were deleted.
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

	en, err := rbac.NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	sto := rbac.NewStore(db, en)
	// Opening the store is the migration: it must not try to insert the
	// defaults over the existing rows.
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
	if len(viewer.Permissions) != 6 {
		t.Errorf("existing permissions were overwritten: %v", viewer.Permissions)
	}
	content, err := sto.Role("content")
	if err != nil {
		t.Fatal(err)
	}
	if content.IsBuiltIn {
		t.Error("the project's own group was labelled as a default")
	}
	// The enforcer picked the stored matrix up.
	if err := en.AssignRole("user:1", rbac.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if !en.HasPerm("user:1", rbac.PermPageCreate) {
		t.Error("policies were not loaded from an existing project")
	}
	if err := en.AssignRole("user:2", rbac.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if !en.HasPerm("user:2", rbac.PermPageView) || en.HasPerm("user:2", rbac.PermPageEdit) {
		t.Error("a stored matrix was not enforced as stored")
	}
	// The editor and moderator defaults were deleted before the upgrade and
	// must stay deleted.
	for _, gone := range []string{rbac.RoleEditor, rbac.RoleModerator} {
		if _, err := sto.Role(gone); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("the %q group, deleted before the upgrade, came back: %v", gone, err)
		}
	}
	// Reopening the store is a no-op for an upgraded project.
	if err := sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	if _, err := sto.Role(rbac.RoleEditor); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a deleted group came back after reopening the store: %v", err)
	}
}

// TestSeededGroupCanBeDeletedAndStaysDeleted: a project that does not need one
// of goTail's default groups deletes it, and reopening the store — the admin
// does that on every start — must not bring it back.
func TestSeededGroupCanBeDeletedAndStaysDeleted(t *testing.T) {
	env := setup(t)

	// The seeded groups are labelled as goTail's defaults.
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

	// Reopening the store (a server restart) re-runs the seeding path.
	if err := env.sto.EnsureStorage(); err != nil {
		t.Fatal(err)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Error("deleted default group came back after reopening the store")
	}
	// The other defaults are untouched, and their matrices are intact.
	editor, err := env.sto.Role(rbac.RoleEditor)
	if err != nil {
		t.Fatal(err)
	}
	if len(editor.Permissions) != 15 || !editor.IsBuiltIn {
		t.Errorf("editor after reopening = %+v", editor)
	}
	if err := env.en.AssignRole("user:1", rbac.RoleEditor); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:1", rbac.PermPagePublish) {
		t.Error("policies were lost while reopening the store")
	}

	// The freed name can be reused, and the new group is the project's own: it
	// carries no default matrix and is not labelled as a default.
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

// TestSeededGroupCanBeRenamed: the defaults are ordinary groups, so a project
// can call them what it likes.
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

// TestGroupRenameMovesAccounts: renaming a group rewrites the accounts that
// hold it, so nobody loses access to the group they were assigned.
func TestGroupRenameMovesAccounts(t *testing.T) {
	env := setup(t)
	if err := env.sto.CreateRole(rbac.Role{Name: "author", DisplayName: "Author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	u := &auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}
	if err := env.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.en.SetRole(fmt.Sprintf("user:%d", u.ID), "author"); err != nil {
		t.Fatal(err)
	}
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
	// The enforcer link follows the rename by itself: no sign-in or restart is
	// needed for a renamed group's members to keep their access.
	if !env.en.HasPerm(fmt.Sprintf("user:%d", u.ID), rbac.PermPageCreate) {
		t.Error("renamed group lost its permission")
	}
	// The old name is gone and the new one is usable again.
	if _, err := env.sto.Role("author"); err == nil {
		t.Error("old group name still resolves")
	}
	if err := env.sto.CreateRole(rbac.Role{Name: "author"}, nil); err != nil {
		t.Errorf("old name cannot be reused: %v", err)
	}
}

// TestUserCounts covers the counting the groups list and the delete guard use.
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

// TestPermissionCatalog: every permission belongs to exactly one catalog
// section, which is what keeps the admin's checkbox matrix complete.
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

// TestRegisterGroupsSection covers the extension point a project uses for its
// own screens: a registered section and its permissions join the catalog, so
// the groups editor offers them and a stored key survives validation.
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

	// The section is in the catalog, after the framework's own, and a project's
	// permission is grantable and enforced like any other.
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
	if err := env.en.AssignRole("user:7", "product_manager"); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm("user:7", publish) {
		t.Error("a registered permission is not enforced")
	}
	if env.en.HasPerm("user:7", rbac.PermPagePublish) {
		t.Error("the group granted something it was not given")
	}

	// Registering the same slug or key twice is a programming error.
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
