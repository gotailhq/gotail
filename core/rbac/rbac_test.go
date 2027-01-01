package rbac_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/rbac"
	"gotail.org/internal/testutil"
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
	if err := sto.EnsureStorage(true); err != nil {
		t.Fatal(err)
	}
	return &storeEnv{db: db, en: en, sto: sto}
}

func (e *storeEnv) create(role rbac.Role, perms []rbac.Perm) error {
	role.Permissions = perms
	return e.db.Create(&role).Error
}

func (e *storeEnv) update(name string, role rbac.Role, perms []rbac.Perm) error {
	done := e.db.Model(&rbac.Role{}).Where("name = ?", name).
		Updates(map[string]any{"name": role.Name, "display_name": role.DisplayName, "description": role.Description, "permissions": perms})
	if done.Error == nil && done.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return done.Error
}

func (e *storeEnv) remove(name string) error {
	return e.db.Where("name = ?", name).Delete(&rbac.Role{}).Error
}

func TestSplitPerm(t *testing.T) {
	obj, act := rbac.SplitPerm(rbac.PermPageCreate.Key())
	if obj != "page" || act != "create" {
		t.Errorf("SplitPerm = %q, %q", obj, act)
	}
}

func TestNoPoliciesWithoutStore(t *testing.T) {
	en := rbac.NewEnforcer()
	if en.HasPerm(rbac.RoleAdmin, rbac.PermPageCreate) {
		t.Error("admin has permissions without stored groups")
	}
}

func TestBuiltInRolesSeeded(t *testing.T) {
	env := setup(t)
	roles, err := env.sto.Roles()
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 4 {
		t.Fatalf("seeded %d groups, want 4", len(roles))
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

	if err := env.sto.EnsureStorage(true); err != nil {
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
	for _, perm := range rbac.AllPermissions() {
		if !env.en.HasPerm(rbac.RoleAdmin, perm) {
			t.Errorf("admin missing %q", perm)
		}
	}
}

func TestEditorScope(t *testing.T) {
	env := setup(t)
	for _, want := range []rbac.Perm{
		rbac.PermPageCreate, rbac.PermPageEdit, rbac.PermPageDelete,
		rbac.PermSnippetCreate, rbac.PermMediaUpload,
	} {
		if !env.en.HasPerm(rbac.RoleEditor, want) {
			t.Errorf("editor should have %q", want)
		}
	}
	for _, denied := range []rbac.Perm{
		rbac.PermUserManage, rbac.PermSettingsEdit, rbac.PermPageApprove,
		rbac.PermPagePublish, rbac.PermPageUnpublish, rbac.PermAuditView,
	} {
		if env.en.HasPerm(rbac.RoleEditor, denied) {
			t.Errorf("editor should NOT have %q", denied)
		}
	}
}

func TestModeratorExtra(t *testing.T) {
	env := setup(t)
	if !env.en.HasPerm(rbac.RoleModerator, rbac.PermPageApprove) || !env.en.HasPerm(rbac.RoleModerator, rbac.PermPageReject) {
		t.Error("moderator should approve/reject")
	}
	if env.en.HasPerm(rbac.RoleModerator, rbac.PermUserManage) {
		t.Error("moderator should not manage users")
	}
}

func TestViewerReadOnly(t *testing.T) {
	env := setup(t)
	for _, want := range []rbac.Perm{rbac.PermPageView, rbac.PermSnippetView, rbac.PermAuditView} {
		if !env.en.HasPerm(rbac.RoleViewer, want) {
			t.Errorf("viewer should have %q", want)
		}
	}
	for _, denied := range []rbac.Perm{rbac.PermPageEdit, rbac.PermSnippetCreate, rbac.PermMediaUpload} {
		if env.en.HasPerm(rbac.RoleViewer, denied) {
			t.Errorf("viewer should NOT have %q", denied)
		}
	}
}

func TestNoRoleNoAccess(t *testing.T) {
	env := setup(t)
	for _, role := range []string{"", "stranger"} {
		if env.en.HasPerm(role, rbac.PermPageCreate) {
			t.Errorf("the group %q has permissions", role)
		}
	}
}

func TestCustomGroup(t *testing.T) {
	env := setup(t)
	if err := env.create(rbac.Role{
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
	if !env.en.HasPerm("publisher", rbac.PermPagePublish) {
		t.Error("custom group policy not effective")
	}
	if env.en.HasPerm("publisher", rbac.PermPageEdit) {
		t.Error("custom group granted a permission it was not given")
	}
}

func TestGroupPermissionUpdateIsImmediate(t *testing.T) {
	env := setup(t)
	if env.en.HasPerm(rbac.RoleEditor, rbac.PermPageApprove) {
		t.Fatal("editor should not approve content yet")
	}
	if err := env.update(rbac.RoleEditor, rbac.Role{
		Name:        rbac.RoleEditor,
		DisplayName: "Editor",
		Description: "Editors, now with deletion.",
	}, []rbac.Perm{rbac.PermPageView, rbac.PermPageEdit, rbac.PermPageDelete}); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm(rbac.RoleEditor, rbac.PermPageDelete) {
		t.Error("granted permission did not reach the enforcer")
	}
	if env.en.HasPerm(rbac.RoleEditor, rbac.PermPagePublish) {
		t.Error("revoked permission still granted")
	}
	if err := env.sto.Reload(); err != nil {
		t.Fatal(err)
	}
	if !env.en.HasPerm(rbac.RoleEditor, rbac.PermPageDelete) || env.en.HasPerm(rbac.RoleEditor, rbac.PermPagePublish) {
		t.Error("stored permissions do not match what was saved")
	}
}

func TestGroupGuards(t *testing.T) {
	env := setup(t)

	if err := env.remove(rbac.RoleViewer); err == nil {
		if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("deleted group still present: %v", err)
		}
	} else {
		t.Errorf("an unused group could not be deleted: %v", err)
	}

	if err := env.create(rbac.Role{Name: "author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.remove("author"); err == nil {
		t.Error("group in use was deleted")
	}
	if err := env.db.Create(&auth.User{Email: "v@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleEditor}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.remove(rbac.RoleEditor); err == nil {
		t.Error("seeded group in use was deleted")
	}
	if err := env.db.Where("email = ?", "a@test.dev").Delete(&auth.User{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.remove("author"); err != nil {
		t.Fatalf("unused group not deleted: %v", err)
	}
	if _, err := env.sto.Role("author"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("group still present after delete: %v", err)
	}

	if err := env.create(rbac.Role{Name: rbac.RoleAdmin}, nil); !errors.Is(err, rbac.ErrRoleExists) {
		t.Errorf("duplicate name accepted: %v", err)
	}
	for _, bad := range []string{"", "with space", "-leading", "1digit", "under_score!"} {
		if err := env.create(rbac.Role{Name: bad}, nil); err == nil {
			t.Errorf("invalid name %q accepted", bad)
		}
	}
	if err := env.create(rbac.Role{Name: "auditor"}, []rbac.Perm{rbac.PermAuditView, "wizard:cast"}); err == nil {
		t.Error("a permission that nobody has registered was accepted")
	}
	if err := env.create(rbac.Role{Name: "auditor"}, []rbac.Perm{rbac.PermAuditView}); err != nil {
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

func TestSeededGroupCanBeDeletedAndStaysDeleted(t *testing.T) {
	env := setup(t)

	viewer, err := env.sto.Role(rbac.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if !viewer.IsBuiltIn {
		t.Error("a seeded group is not marked as a default")
	}

	if err := env.remove(rbac.RoleViewer); err != nil {
		t.Fatalf("seeded group not deleted: %v", err)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("group survived deletion: %v", err)
	}

	// A server restart runs the seeding path again.
	if err := env.sto.EnsureStorage(true); err != nil {
		t.Fatal(err)
	}
	if _, err := env.sto.Role(rbac.RoleViewer); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Error("deleted default group came back after reopening the store")
	}
	editor, err := env.sto.Role(rbac.RoleEditor)
	if err != nil {
		t.Fatal(err)
	}
	if len(editor.Permissions) != 14 || !editor.IsBuiltIn {
		t.Errorf("editor after reopening = %+v", editor)
	}
	if !env.en.HasPerm(rbac.RoleEditor, rbac.PermPageEdit) {
		t.Error("policies were lost while reopening the store")
	}

	if err := env.create(rbac.Role{Name: rbac.RoleViewer, DisplayName: "Read only"}, []rbac.Perm{rbac.PermPageView}); err != nil {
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

func TestModeratorsComeWithThePages(t *testing.T) {
	sto := rbac.NewStore(testutil.NewTestDB(t, &auth.User{}), nil)
	for _, c := range []struct {
		pages bool
		want  string
	}{{false, "admin editor viewer"}, {true, "admin editor moderator viewer"}} {
		if err := sto.EnsureStorage(c.pages); err != nil {
			t.Fatal(err)
		}
		roles, err := sto.Roles()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range roles {
			got = append(got, r.Name)
			if !c.pages && strings.Contains(r.Description, "page") {
				t.Errorf("without pages, %s: %s", r.Name, r.Description)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("groups with pages %v: %v, want %s", c.pages, got, c.want)
		}
	}
}

func TestSeededGroupCanBeRenamed(t *testing.T) {
	env := setup(t)
	if err := env.update(rbac.RoleViewer, rbac.Role{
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
	if err := env.create(rbac.Role{Name: "author", DisplayName: "Author"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	u := &auth.User{Email: "a@test.dev", PasswordHash: "x", IsActive: true, Role: "author"}
	if err := env.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.update("author", rbac.Role{Name: "writers", DisplayName: "Writers"}, []rbac.Perm{rbac.PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	var stored auth.User
	if err := env.db.First(&stored, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Role != "writers" {
		t.Errorf("account role after rename = %q, want writers", stored.Role)
	}
	if !env.en.HasPerm(stored.Role, rbac.PermPageCreate) {
		t.Error("renamed group lost its permission")
	}
	if _, err := env.sto.Role("author"); err == nil {
		t.Error("old group name still resolves")
	}
	if err := env.create(rbac.Role{Name: "author"}, nil); err != nil {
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
}

type softAccount struct {
	auth.User
	DeletedAt gorm.DeletedAt
}

func (softAccount) TableName() string { return "soft_accounts" }

func TestDeletedAccountsDoNotCount(t *testing.T) {
	auth.RegisterUserModel(&softAccount{})
	defer auth.RegisterUserModel(nil)
	db := testutil.NewTestDB(t, &softAccount{})
	sto := rbac.NewStore(db, rbac.NewEnforcer())
	if err := sto.EnsureStorage(true); err != nil {
		t.Fatal(err)
	}
	last := &softAccount{User: auth.User{Email: "last@test.dev", PasswordHash: "x", Role: rbac.RoleModerator}}
	if err := db.Create(last).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(last).Error; err != nil {
		t.Fatal(err)
	}
	if counts, err := sto.UserCounts(); err != nil || len(counts) != 0 {
		t.Errorf("the groups have %v accounts (%v), want none", counts, err)
	}
	if err := db.Delete(&rbac.Role{Name: rbac.RoleModerator}).Error; err != nil {
		t.Errorf("deleting the group of a deleted account: %v", err)
	}
}

func TestAnotherServerChangesAGroup(t *testing.T) {
	env := setup(t)
	defer rbac.SetMaxPolicyAge(5 * time.Second)
	env.sto.WatchPolicies(t.Context())
	if err := env.db.Where("role_name = ?", rbac.RoleEditor).Delete(&rbac.RolePermission{}).Error; err != nil {
		t.Fatal(err)
	}
	if env.sto.WatchPolicies(t.Context()); !env.en.HasPerm(rbac.RoleEditor, rbac.PermPageView) {
		t.Error("the groups are read at every request")
	}
	rbac.SetMaxPolicyAge(0)
	if env.sto.WatchPolicies(t.Context()); env.en.HasPerm(rbac.RoleEditor, rbac.PermPageView) {
		t.Error("the group keeps a permission that another server took away")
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
	if err := env.create(rbac.Role{Name: "product_manager"}, []rbac.Perm{view, publish}); err != nil {
		t.Fatal(err)
	}
	stored, err := env.sto.Role("product_manager")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Permissions) != 2 {
		t.Fatalf("stored permissions = %v: a registered key was dropped", stored.Permissions)
	}
	if !env.en.HasPerm("product_manager", publish) {
		t.Error("a registered permission is not enforced")
	}
	if env.en.HasPerm("product_manager", rbac.PermPagePublish) {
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
	if msg := rbac.ValidateRoleName("new"); msg == "" {
		t.Error("the name that is an address of the admin was accepted")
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

func TestAGroupIsRenamedWhileSomebodySavesIt(t *testing.T) {
	env := setup(t)
	perms := rbac.AllPermissions()
	if err := env.create(rbac.Role{Name: "team0"}, perms); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		name, next := fmt.Sprint("team", i), fmt.Sprint("team", i+1)
		var renamed, saved error
		var both sync.WaitGroup
		both.Go(func() { renamed = env.update(name, rbac.Role{Name: next}, perms) })
		both.Go(func() { saved = env.update(name, rbac.Role{Name: name, DisplayName: "Team"}, perms) })
		both.Wait()
		if renamed != nil || saved != nil && !errors.Is(saved, gorm.ErrRecordNotFound) {
			t.Fatalf("round %d: renaming: %v, saving: %v", i, renamed, saved)
		}
		var left int64
		if err := env.db.Model(&rbac.RolePermission{}).Where("role_name = ?", name).Count(&left).Error; err != nil || left > 0 {
			t.Fatalf("round %d: %d permissions of a group that is gone, %v", i, left, err)
		}
	}
}

func TestAGroupIsSavedWithItsPermissionsOrNotAtAll(t *testing.T) {
	env := setup(t)
	if err := env.db.Migrator().DropTable(&rbac.RolePermission{}); err != nil {
		t.Fatal(err)
	}
	if err := env.create(rbac.Role{Name: "half"}, []rbac.Perm{rbac.PermPageView}); err == nil {
		t.Fatal("a group was created without a place for its permissions")
	}
	if _, err := env.sto.Role("half"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("the group without permissions exists: %v", err)
	}
}
