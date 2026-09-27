package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// roleNamesOf extracts the names from the groups list response.
func roleNamesOf(t *testing.T, out map[string]any) map[string]map[string]any {
	t.Helper()
	rows, _ := out["roles"].([]any)
	byName := map[string]map[string]any{}
	for _, r := range rows {
		m, _ := r.(map[string]any)
		byName[fmt.Sprint(m["name"])] = m
	}
	return byName
}

// permField returns the permission matrix of a group form.
func permField(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	m, _ := out["permissions"].(map[string]any)
	if m == nil {
		t.Fatalf("response has no permission matrix: %v", out)
	}
	return m
}

// checkedPerms lists the permission keys the matrix reports as granted.
func checkedPerms(t *testing.T, out map[string]any) []string {
	t.Helper()
	groups, _ := permField(t, out)["groups"].([]any)
	var keys []string
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		perms, _ := gm["permissions"].([]any)
		for _, p := range perms {
			pm, _ := p.(map[string]any)
			if pm["checked"] == true {
				keys = append(keys, fmt.Sprint(pm["key"]))
			}
		}
	}
	return keys
}

// TestGroupsCRUDAndEnforcement walks the whole feature: a project-defined group
// with a hand-picked permission matrix, an account assigned to it in the admin,
// the resulting access in the JSON API, and the guards that keep the last way
// into the admin open.
func TestGroupsCRUDAndEnforcement(t *testing.T) {
	env := newEnv(t)

	// The built-in groups are seeded and listable, with their default matrices.
	w, out := doJSON(t, env, "GET", "/admin/api/roles", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("roles list: %d %s", w.Code, w.Body.String())
	}
	byName := roleNamesOf(t, out)
	for _, name := range rbac.RoleNames() {
		row, ok := byName[name]
		if !ok {
			t.Fatalf("seeded group %q missing from the list: %v", name, out)
		}
		if row["is_built_in"] != true {
			t.Errorf("group %q not marked built-in: %v", name, row)
		}
		if fmt.Sprint(row["description"]) == "" || fmt.Sprint(row["label"]) == "" {
			t.Errorf("group %q lacks a label/description: %v", name, row)
		}
	}
	if len(byName) != len(rbac.RoleNames()) {
		t.Fatalf("groups list has %d entries, want %d: %v", len(byName), len(rbac.RoleNames()), byName)
	}

	// The catalog the matrix is built from is complete.
	w, out = doJSON(t, env, "GET", "/admin/api/permissions", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("permissions: %d %s", w.Code, w.Body.String())
	}
	groups, _ := out["groups"].([]any)
	total := 0
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		perms, _ := gm["permissions"].([]any)
		total += len(perms)
	}
	if total != len(rbac.AllPermissions()) {
		t.Errorf("catalog lists %d permissions, want %d", total, len(rbac.AllPermissions()))
	}

	// The new-group form starts empty.
	w, out = doJSON(t, env, "GET", "/admin/api/roles/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("roles/new: %d %s", w.Code, w.Body.String())
	}
	if got := checkedPerms(t, out); len(got) != 0 {
		t.Errorf("new group form pre-grants permissions: %v", got)
	}
	if findUserField(t, out, "name")["required"] != true {
		t.Error("group name should be required")
	}

	// Create a group that may use the admin, write content and upload media.
	w, out = doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name":         "writer",
		"display_name": "Writer",
		"description":  "Writes and uploads, cannot publish.",
		"permissions":  []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key(), rbac.PermPageCreate.Key(), rbac.PermPageEdit.Key(), rbac.PermMediaUpload.Key()},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create group: %d %s", w.Code, w.Body.String())
	}
	created := checkedPerms(t, out)
	if len(created) != 5 {
		t.Errorf("created group permissions = %v", created)
	}

	// It shows up in the list and in the account role picker.
	w, out = doJSON(t, env, "GET", "/admin/api/roles", env.admin, nil)
	if row := roleNamesOf(t, out)["writer"]; row == nil || row["is_built_in"] == true {
		t.Errorf("custom group missing or marked built-in: %v", out)
	} else if fmt.Sprint(row["label"]) != "Writer" {
		t.Errorf("custom group label = %v", row["label"])
	}
	w, out = doJSON(t, env, "GET", "/admin/api/users/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("user form: %d", w.Code)
	}
	found := false
	for _, o := range findUserField(t, out, "role")["options"].([]any) {
		m, _ := o.(map[string]any)
		if fmt.Sprint(m["value"]) == "writer" {
			found = true
			if fmt.Sprint(m["label"]) == "writer" {
				t.Errorf("group option has no description: %v", m)
			}
		}
	}
	if !found {
		t.Error("custom group not offered in the role picker")
	}

	// Assign it to an account and sign in with it.
	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "writer@test.dev", "password": "pw-writer", "role": "writer", "is_active": "1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create writer: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "writer@test.dev", "password": "pw-writer"})
	if w.Code != http.StatusOK {
		t.Fatalf("login as writer: %d %v", w.Code, out)
	}
	writer := sessionCookie(t, w)

	// /me reports the group's permissions, which is what the admin navigates by.
	w, out = doJSON(t, env, "GET", "/admin/api/me", writer, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me: %d", w.Code)
	}
	user, _ := out["user"].(map[string]any)
	perms := map[string]bool{}
	listed, _ := user["permissions"].([]any)
	for _, p := range listed {
		perms[fmt.Sprint(p)] = true
	}
	if !perms[rbac.PermPageCreate.Key()] || !perms[rbac.PermMediaUpload.Key()] {
		t.Errorf("writer permissions = %v", listed)
	}
	if perms[rbac.PermPagePublish.Key()] || perms[rbac.PermUserManage.Key()] {
		t.Errorf("writer holds permissions it was not granted: %v", listed)
	}
	if fmt.Sprint(user["role"]) != "writer" {
		t.Errorf("me role = %v", user["role"])
	}

	// The API enforces the matrix: allowed, then refused.
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", writer, nil); w.Code != http.StatusOK {
		t.Errorf("writer cannot list pages: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/users", writer, nil); w.Code != http.StatusForbidden {
		t.Errorf("writer reached the users list: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles", writer, nil); w.Code != http.StatusForbidden {
		t.Errorf("writer reached the groups list: %d", w.Code)
	}

	var root struct {
		ID uint
	}
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
		t.Fatalf("root page lookup: %d %v", root.ID, err)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/pages", writer, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Written", "slug": "written",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("writer cannot create a page: %d %s", w.Code, w.Body.String())
	}
	pageID := fmt.Sprint(uint(out["id"].(float64)))
	if w, _ := doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%s/publish", pageID), writer, nil); w.Code != http.StatusForbidden {
		t.Errorf("writer published a page: %d", w.Code)
	}

	// Widening the group from the groups screen takes effect immediately.
	w, _ = doJSON(t, env, "PUT", "/admin/api/roles/writer", env.admin, map[string]any{
		"name":         "writer",
		"display_name": "Writer",
		"description":  "Writes, uploads and publishes.",
		"permissions":  []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key(), rbac.PermPageCreate.Key(), rbac.PermPageEdit.Key(), rbac.PermPagePublish.Key(), rbac.PermMediaUpload.Key()},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update group: %d %s", w.Code, w.Body.String())
	}
	if w, out := doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%s/publish", pageID), writer, nil); w.Code != http.StatusOK {
		t.Errorf("granted permission not effective: %d %s", w.Code, out)
	}

	// Removing it again revokes access just as quickly.
	w, _ = doJSON(t, env, "PUT", "/admin/api/roles/writer", env.admin, map[string]any{
		"name": "writer", "display_name": "Writer",
		"permissions": []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key(), rbac.PermPageCreate.Key()},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("narrow group: %d %s", w.Code, w.Body.String())
	}
	if w, _ := doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%s/unpublish", pageID), writer, nil); w.Code != http.StatusForbidden {
		t.Errorf("revoked permission still effective: %d", w.Code)
	}

	// Guards: a group in use cannot be deleted, unknown roles and permission
	// keys are refused. goTail's default groups are ordinary groups, so a
	// project that does not need one can delete it — permanently.
	if w, out := doJSON(t, env, "DELETE", "/admin/api/roles/admin", env.admin, nil); w.Code != http.StatusNoContent {
		t.Errorf("unused seeded group not deleted: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/admin", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted seeded group still resolves: %d", w.Code)
	}
	// A restart runs the seeding path again and must not resurrect it.
	env.restart(t)
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/admin", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted seeded group came back after a restart: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/editor", env.admin, nil); w.Code != http.StatusOK {
		t.Errorf("the other seeded groups were lost: %d", w.Code)
	}
	// A seeded group that accounts hold is guarded like any other: the fixture's
	// editor account is in this group, so deleting it is refused. (The block below
	// covers the same rule for a group created during the test.)
	if w, out := doJSON(t, env, "DELETE", "/admin/api/roles/editor", env.admin, nil); w.Code != http.StatusBadRequest {
		t.Errorf("seeded group in use deleted: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "mod@test.dev", "password": "pw-mod-123", "role": rbac.RoleModerator, "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create moderator account: %d", w.Code)
	}
	if w, out := doJSON(t, env, "DELETE", "/admin/api/roles/moderator", env.admin, nil); w.Code != http.StatusBadRequest {
		t.Errorf("seeded group in use deleted: %d %v", w.Code, out)
	}
	// The freed name can be reused: the new group is the project's own, so it is
	// not labelled as a default and keeps only the permissions it was given.
	if w, _ := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "admin", "display_name": "Operators", "permissions": []string{rbac.PermPageView.Key()},
	}); w.Code != http.StatusCreated {
		t.Errorf("the freed name cannot be reused: %d", w.Code)
	}
	if w, out := doJSON(t, env, "GET", "/admin/api/roles/admin", env.admin, nil); w.Code != http.StatusOK {
		t.Errorf("recreated group missing: %d", w.Code)
	} else if out["is_built_in"] == true {
		t.Errorf("a recreated group is labelled as a default: %v", out)
	}
	if w, out := doJSON(t, env, "DELETE", "/admin/api/roles/writer", env.admin, nil); w.Code != http.StatusBadRequest {
		t.Errorf("group in use deleted: %d %v", w.Code, out)
	} else if msg := fmt.Sprint(out["error"]); msg == "" || msg[:1] == " " {
		t.Errorf("delete refusal lacks a message: %v", out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{"name": rbac.RoleModerator}); w.Code != http.StatusBadRequest {
		t.Errorf("duplicate group name accepted: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{"name": "Bad Name"}); w.Code != http.StatusBadRequest {
		t.Errorf("invalid group name accepted: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/nope", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown group: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", writerID(t, env, "writer@test.dev")), env.admin, map[string]string{
		"email": "writer@test.dev", "role": "wizard", "is_active": "1",
	}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown group assigned to an account: %d", w.Code)
	}

	// Unknown permission keys cannot be smuggled into a group.
	w, out = doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "sneaky", "permissions": []string{"page:publish", "wizard:cast"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create sneaky: %d %s", w.Code, w.Body.String())
	}
	if got := checkedPerms(t, out); len(got) != 1 || got[0] != rbac.PermPagePublish.Key() {
		t.Errorf("stored permissions = %v, want only page:publish", got)
	}

	// Renaming a group carries its accounts over.
	w, out = doJSON(t, env, "PUT", "/admin/api/roles/sneaky", env.admin, map[string]any{
		"name": "publisher", "display_name": "Publisher", "permissions": []string{rbac.PermPagePublish.Key()},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rename group: %d %s", w.Code, w.Body.String())
	}
	if fmt.Sprint(out["name"]) != "publisher" {
		t.Errorf("rename response name = %v", out["name"])
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/sneaky", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("old group name still resolves: %d", w.Code)
	}

	// Moving the writer account elsewhere frees its group for deletion.
	writerIDv := writerID(t, env, "writer@test.dev")
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", writerIDv), env.admin, map[string]string{
		"email": "writer@test.dev", "role": rbac.RoleViewer, "is_active": "1",
	}); w.Code != http.StatusOK {
		t.Fatalf("reassign writer: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "DELETE", "/admin/api/roles/writer", env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete unused group: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/roles/writer", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted group still resolves: %d", w.Code)
	}
}

// writerID looks an account up by email.
func writerID(t *testing.T, env *testEnv, email string) uint {
	t.Helper()
	var u auth.User
	if err := env.db.Where("email = ?", email).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// TestSettingsListsGroups: the Settings screen and the sidebar read the same
// ordered section list, with Groups next to Sites.
func TestSettingsListsGroups(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/settings", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", w.Code, w.Body.String())
	}
	if out["show_groups"] != true || out["show_sites"] != true {
		t.Errorf("settings does not offer both sections: %v", out)
	}
	items, _ := out["items"].([]any)
	var keys []string
	for _, it := range items {
		m, _ := it.(map[string]any)
		keys = append(keys, fmt.Sprint(m["key"]))
	}
	if len(keys) < 2 || keys[0] != "sites" || keys[1] != "groups" {
		t.Fatalf("settings sections = %v, want sites then groups first", keys)
	}

	// The type directory still drives the project's own setting screens.
	w, out = doJSON(t, env, "GET", "/admin/api/settings-types", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings-types: %d", w.Code)
	}
	types, _ := out["types"].([]any)
	if len(types) != 4 { // the four registered fixture types
		t.Errorf("setting types = %d, want 4", len(types))
	}
}

// TestNonManageRoleCannotChangeOwnAccess: an account with a custom group opens
// its own profile (name, email, password) but cannot widen its own access.
func TestNonManageRoleCannotChangeOwnAccess(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "reader", "display_name": "Reader", "permissions": []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key()},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create reader group: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "reader@test.dev", "password": "pw-reader", "role": "reader", "is_active": "1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create reader: %d %v", w.Code, out)
	}
	id := writerID(t, env, "reader@test.dev")
	tok, err := env.sessions.Create(id, "reader@test.dev", false)
	if err != nil {
		t.Fatal(err)
	}

	// Own profile: allowed, and without the group/active controls.
	w, out = doJSON(t, env, "GET", fmt.Sprintf("/admin/api/users/%d", id), tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("own profile: %d %s", w.Code, w.Body.String())
	}
	fields, _ := out["fields"].([]any)
	for _, f := range fields {
		m, _ := f.(map[string]any)
		if name := fmt.Sprint(m["name"]); name == "role" || name == "is_active" || name == "is_superuser" {
			t.Errorf("profile form offers %q to an account that cannot manage accounts", name)
		}
	}
	// Someone else's account: refused.
	w, _ = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", writerID(t, env, "admin@test.dev")), tok,
		map[string]string{"email": "admin@test.dev", "first_name": "Hacked"})
	if w.Code != http.StatusForbidden {
		t.Errorf("reader edited another account: %d", w.Code)
	}
	// Own profile save works and leaves the group alone even when one is sent.
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", id), tok, map[string]string{
		"email": "reader@test.dev", "first_name": "Rea", "last_name": "Der", "password": "pw-new", "role": rbac.RoleAdmin,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("profile save: %d %s", w.Code, w.Body.String())
	}
	var u auth.User
	if err := env.db.First(&u, id).Error; err != nil {
		t.Fatal(err)
	}
	if u.Role != "reader" {
		t.Errorf("profile edit changed the group to %q", u.Role)
	}
	if u.FirstName != "Rea" {
		t.Errorf("profile edit did not save the name: %q", u.FirstName)
	}
	if !auth.CheckPassword(u.PasswordHash, "pw-new") {
		t.Error("profile edit did not save the password")
	}
	if env.enforcer.HasPerm(fmt.Sprintf("user:%d", id), rbac.PermUserManage) {
		t.Error("profile edit widened access")
	}
}
