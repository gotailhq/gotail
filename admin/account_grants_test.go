package admin_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

func TestManagersCannotTouchSuperusers(t *testing.T) {
	env := newEnv(t)
	manager := addAccount(t, env, "manager@test.dev", rbac.RoleAdmin)
	path := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "admin@test.dev"))
	doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "second@test.dev", "password": "long-enough", "is_superuser": "true",
	})

	for name, body := range map[string]map[string]string{
		"change the email of": {"email": "mine@test.dev"},
		"deactivate":          {"is_active": ""},
		"regroup":             {"role": rbac.RoleViewer},
	} {
		if w, out := doJSON(t, env, "PUT", path, manager, body); w.Code != http.StatusForbidden {
			t.Errorf("a manager could %s a superuser: %d %v", name, w.Code, out)
		}
	}
	if w, _ := doJSON(t, env, "DELETE", path, manager, nil); w.Code != http.StatusForbidden {
		t.Errorf("a manager could delete a superuser: %d", w.Code)
	}
	_, out := doJSON(t, env, "GET", path, manager, nil)
	if user := out["user"].(map[string]any); user["can_edit"] != false {
		t.Errorf("the screen offers the edit form: %v", user)
	}
	if fields := out["fields"].([]any); len(fields) != 0 {
		t.Errorf("fields = %v, want none", fields)
	}

	second := signIn(t, env, "second@test.dev", "long-enough")
	if w, out := doJSON(t, env, "PUT", path, second, map[string]string{"last_name": "Changed"}); w.Code != http.StatusOK {
		t.Errorf("a superuser could not edit another one: %d %v", w.Code, out)
	}
}

// Neither an account nor a group may be used to get a permission one does not hold.
func TestNobodyGrantsMoreThanTheyHold(t *testing.T) {
	env := newEnv(t)
	held := []string{
		rbac.PermAdminAccess.Key(), rbac.PermUserView.Key(), rbac.PermUserManage.Key(),
		rbac.PermSettingsView.Key(), rbac.PermSettingsEdit.Key(), rbac.PermPageView.Key(),
	}
	group := func(session, method, path, name string, perms ...string) int {
		w, _ := doJSON(t, env, method, path, session, map[string]any{"name": name, "permissions": perms})
		return w.Code
	}
	if code := group(env.admin, "POST", "/admin/api/roles", "staff", held...); code != http.StatusCreated {
		t.Fatalf("create the group: %d", code)
	}
	if code := group(env.admin, "POST", "/admin/api/roles", "readers", rbac.PermAdminAccess.Key(), rbac.PermPageView.Key()); code != http.StatusCreated {
		t.Fatalf("create the smaller group: %d", code)
	}
	staff := addAccount(t, env, "staff@test.dev", "staff")
	publish := rbac.PermPagePublish.Key()

	if code := group(staff, "PUT", "/admin/api/roles/staff", "staff", append(slices.Clone(held), publish)...); code != http.StatusForbidden {
		t.Errorf("widening one's own group: %d, want 403", code)
	}
	if code := group(staff, "POST", "/admin/api/roles", "helpers", publish); code != http.StatusForbidden {
		t.Errorf("creating a group with a permission one lacks: %d, want 403", code)
	}
	if code := group(staff, "POST", "/admin/api/roles", "helpers", rbac.PermPageView.Key()); code != http.StatusCreated {
		t.Errorf("creating a group within one's own permissions: %d, want 201", code)
	}
	// What the group already holds may stay, and may be taken away.
	if code := group(staff, "PUT", "/admin/api/roles/editor", "editor", publish, rbac.PermPageView.Key()); code != http.StatusOK {
		t.Errorf("trimming a group: %d, want 200", code)
	}

	editor := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	put := func(role string) int {
		w, _ := doJSON(t, env, "PUT", editor, staff, map[string]string{"role": role})
		return w.Code
	}
	if code := put(rbac.RoleAdmin); code != http.StatusForbidden {
		t.Errorf("moving an account to a stronger group: %d, want 403", code)
	}
	if code := put(rbac.RoleEditor); code != http.StatusOK {
		t.Errorf("keeping the group of an account: %d, want 200", code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/users", staff, map[string]string{
		"email": "strong@test.dev", "password": "long-enough", "role": rbac.RoleAdmin,
	}); w.Code != http.StatusForbidden {
		t.Errorf("creating an account in a stronger group: %d, want 403", w.Code)
	}

	options := func(path string) []string {
		_, out := doJSON(t, env, "GET", path, staff, nil)
		var names []string
		for _, o := range fieldByName(t, out, "role")["options"].([]any) {
			names = append(names, o.(map[string]any)["value"].(string))
		}
		return names
	}
	if got := options(editor); !slices.Equal(got, []string{"", "editor", "helpers", "readers", "staff"}) {
		t.Errorf("groups offered for an editor = %q", got)
	}
	if got := options("/admin/api/users/new"); !slices.Equal(got, []string{"", "helpers", "readers", "staff"}) {
		t.Errorf("groups offered for a new account = %q", got)
	}
	if code := put("readers"); code != http.StatusOK {
		t.Errorf("moving an account to a weaker group: %d, want 200", code)
	}

	_, out := doJSON(t, env, "GET", "/admin/api/roles/editor", staff, nil)
	unavailable := map[string]bool{}
	for _, g := range out["permissions"].(map[string]any)["groups"].([]any) {
		for _, p := range g.(map[string]any)["permissions"].([]any) {
			if view := p.(map[string]any); view["unavailable"] == true {
				unavailable[view["key"].(string)] = true
			}
		}
	}
	if unavailable[publish] || unavailable[rbac.PermPageView.Key()] || !unavailable[rbac.PermPageDelete.Key()] {
		t.Errorf("greyed-out permissions = %v", unavailable)
	}
}
