package admin_test

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/rbac"
)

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

func permField(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	m, _ := out["permissions"].(map[string]any)
	if m == nil {
		t.Fatalf("response has no permission matrix: %v", out)
	}
	return m
}

func checkedPerms(t *testing.T, out map[string]any) []string {
	t.Helper()
	matrix := permField(t, out)
	offered := 0
	for _, g := range matrix["groups"].([]any) {
		offered += len(g.(map[string]any)["permissions"].([]any))
	}
	if want := len(rbac.AllPermissions()); offered != want {
		t.Errorf("the form offers %d permissions, want %d", offered, want)
	}
	var keys []string
	for _, key := range matrix["selected"].([]any) {
		keys = append(keys, fmt.Sprint(key))
	}
	return keys
}

func TestGroupsCRUDAndEnforcement(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/roles", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("roles list: %d %s", w.Code, w.Body.String())
	}
	byName := roleNamesOf(t, out)
	for _, name := range []string{rbac.RoleViewer, rbac.RoleEditor, rbac.RoleModerator, rbac.RoleAdmin} {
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
	if len(byName) != 4 {
		t.Fatalf("groups list has %d entries, want 4: %v", len(byName), byName)
	}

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

	w, out = doJSON(t, env, "GET", "/admin/api/roles/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("roles/new: %d %s", w.Code, w.Body.String())
	}
	if got := checkedPerms(t, out); len(got) != 1 || got[0] != rbac.PermAdminAccess.Key() {
		t.Errorf("a new group starts with %v, want the way into the admin", got)
	}
	if findUserField(t, out, "name")["required"] != true {
		t.Error("group name should be required")
	}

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
	if len(created) != 6 { // media:upload needs media:view
		t.Errorf("created group permissions = %v", created)
	}

	_, out = doJSON(t, env, "GET", "/admin/api/roles", env.admin, nil)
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
	if err := env.db.Table("gotail_pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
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

	// A changed group applies to a session that is already open.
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

	// The default groups are ordinary groups, so an unused one can be deleted.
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
	// The fixture's editor account is in this group.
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
	// A new group under the freed name is the project's own, not a default.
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
	if w, _ := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{"name": rbac.RoleModerator}); w.Code != http.StatusConflict {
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
	if got := checkedPerms(t, out); fmt.Sprint(got) != "[page:publish page:view]" {
		t.Errorf("stored permissions = %v, want page:publish and what it needs", got)
	}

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

func TestSettingsListsGroups(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/settings", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", w.Code, w.Body.String())
	}
	if out["groups"] != true || out["sites"] != true {
		t.Errorf("settings does not offer both sections: %v", out)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/settings-types", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings-types: %d", w.Code)
	}
	types, _ := out["types"].([]any)
	if len(types) != 6 { // the registered fixture types
		t.Errorf("setting types = %d, want 6", len(types))
	}
}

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
	tok, err := env.sessions.Create(id, false)
	if err != nil {
		t.Fatal(err)
	}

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
	w, _ = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", writerID(t, env, "admin@test.dev")), tok,
		map[string]string{"email": "admin@test.dev", "first_name": "Hacked"})
	if w.Code != http.StatusForbidden {
		t.Errorf("reader edited another account: %d", w.Code)
	}
	// A submitted group is ignored, not refused.
	w, _ = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", id), tok, map[string]string{
		"email": "reader@test.dev", "first_name": "Rea", "last_name": "Der", "password": "pw-reader-2", "role": rbac.RoleAdmin,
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
	if !auth.CheckPassword(u.PasswordHash, "pw-reader-2") {
		t.Error("profile edit did not save the password")
	}
}

// Two people may have the same form open.
func TestGroupsSitesAndRedirectsKeepWhatIsNotSent(t *testing.T) {
	env := newEnv(t)
	site, _ := createTestSite(t, env)
	_, redirect := doJSON(t, env, "POST", "/admin/api/redirects", env.admin, map[string]string{"site": site, "old_path": "/old", "url": "/new"})
	for path, field := range map[string]string{"roles/editor": "description", "sites/" + site: "site_name", fmt.Sprint("redirects/", redirect["id"]): "temporary"} {
		path = "/admin/api/" + path
		_, before := doJSON(t, env, "GET", path, env.admin, nil)
		if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{field: "1"}); w.Code != http.StatusOK {
			t.Errorf("%s: %d %v", path, w.Code, out)
		}
		_, after := doJSON(t, env, "GET", path, env.admin, nil)
		want := formValues(before)
		want[field] = "1"
		if got := formValues(after); !maps.Equal(got, want) || !reflect.DeepEqual(after["permissions"], before["permissions"]) {
			t.Errorf("%s has %v\nwant %v", path, after, want)
		}
	}

	path := "/admin/api/roles/editor"
	_, out := doJSON(t, env, "GET", path, env.admin, nil)
	before := checkedPerms(t, out)
	_, out = doJSON(t, env, "PUT", path, env.admin, map[string]any{"ticked": map[string]bool{"page:approve": true, "page:delete": false}})
	if after := checkedPerms(t, out); len(after) != len(before) || !slices.Contains(after, "page:approve") || slices.Contains(after, "page:delete") {
		t.Errorf("two boxes made %v out of %v", after, before)
	}
	// Whoever takes the right to see pages away has not seen that somebody else has ticked page:approve since.
	_, out = doJSON(t, env, "PUT", path, env.admin, map[string]any{"ticked": map[string]bool{"page:view": false}})
	if after := checkedPerms(t, out); slices.ContainsFunc(after, func(key string) bool { return strings.HasPrefix(key, "page:") }) || !slices.Contains(after, "media:view") {
		t.Errorf("without page:view the group has %v", after)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermSettingsView, rbac.PermSettingsEdit)
	if w, _ := doJSON(t, env, "PUT", path, env.editor, map[string]any{"ticked": map[string]bool{"page:publish": true}}); w.Code != http.StatusForbidden {
		t.Errorf("ticking what one does not hold: %d, want 403", w.Code)
	}
}

func TestAGroupWithoutItsViewPermission(t *testing.T) {
	env := newEnv(t)
	perms := []rbac.Perm{rbac.PermAdminAccess, rbac.PermPageEdit}
	if err := rbac.NewStore(env.db, env.enforcer).CreateRole(rbac.Role{Name: "writers"}, perms); err != nil {
		t.Fatal(err)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermSettingsView, rbac.PermSettingsEdit)
	w, out := doJSON(t, env, "PUT", "/admin/api/roles/writers", env.editor, map[string]any{"name": "writers", "description": "New", "permissions": rbac.Keys(perms)})
	if w.Code != http.StatusOK {
		t.Errorf("changing only the description: %d %v", w.Code, out)
	}
}

// An unregistered key has no permission of its own, but its object's view permission is
// registered. Adding views before unknown keys are dropped used to let a settings editor
// grant themselves page:view, user:view and audit:view this way.
func TestUnknownPermissionKeysDoNotGrantTheirView(t *testing.T) {
	env := newEnv(t)
	w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "settings-only", "display_name": "Settings only",
		"permissions": []string{
			rbac.PermAdminAccess.Key(), rbac.PermSettingsView.Key(), rbac.PermSettingsEdit.Key(),
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create settings-only group: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "settings@test.dev", "password": "pw-settings-1", "role": "settings-only", "is_active": "1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create settings account: %d %v", w.Code, out)
	}
	tok := signIn(t, env, "settings@test.dev", "pw-settings-1")

	w, out = doJSON(t, env, "PUT", "/admin/api/roles/settings-only", tok, map[string]any{
		"name": "settings-only", "display_name": "Settings only",
		"permissions": []string{
			rbac.PermAdminAccess.Key(), rbac.PermSettingsView.Key(), rbac.PermSettingsEdit.Key(),
			"page:bogus", "user:bogus", "audit:bogus",
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("saving the group with unknown keys: %d %v", w.Code, out)
	}
	for _, path := range []string{"/admin/api/pages", "/admin/api/users", "/admin/api/audit"} {
		if w, _ := doJSON(t, env, "GET", path, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("GET %s after the save = %d, want 403", path, w.Code)
		}
	}
}

func TestWrongIdentifiersOfGroups(t *testing.T) {
	env := newEnv(t)
	for _, name := range []string{"", "2nd-line", "new", "editor", strings.Repeat("a", 51)} {
		w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{"name": name, "display_name": "Writers"})
		if w.Code < 400 || !strings.Contains(strings.ToLower(fmt.Sprint(out["error"])), "identifier") || fmt.Sprint(out["fields"]) != "[name]" {
			t.Errorf("%q: %d %v", name, w.Code, out)
		}
	}
}
