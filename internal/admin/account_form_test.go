package admin_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/rbac"
)

func account(t *testing.T, env *testEnv, email string) *auth.User {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("loading %s: %v", email, err)
	}
	return u.Base()
}

// addAccount adds an account and returns the session it gets by signing in.
func addAccount(t *testing.T, env *testEnv, email, group string) string {
	t.Helper()
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": email, "password": "long-enough", "role": group, "is_active": "true",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create %s: %d %v", email, w.Code, out)
	}
	return signIn(t, env, email, "long-enough")
}

func TestNewAccountIsStoredAsSubmitted(t *testing.T) {
	env := newEnv(t)
	_, form := doJSON(t, env, "GET", "/admin/api/users/new", env.admin, nil)
	vals := formValues(form)
	vals["email"], vals["password"] = "off@test.dev", "long-enough"
	vals["role"], vals["is_active"] = "", ""
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, vals); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	u := account(t, env, "off@test.dev")
	if u.IsActive {
		t.Error("an account created as inactive is active")
	}
	if u.Role != "" {
		t.Errorf("an account created without a group got %q", u.Role)
	}

	vals["email"], vals["is_active"] = "on@test.dev", "false"
	doJSON(t, env, "POST", "/admin/api/users", env.admin, vals)
	if account(t, env, "on@test.dev").IsActive {
		t.Error(`is_active "false" was read as true`)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, vals)
	if w.Code != http.StatusConflict || out["error"] != "Email is already taken by another account." {
		t.Errorf("a taken email: %d %v", w.Code, out)
	}
}

func TestAccountUpdateKeepsWhatIsNotSent(t *testing.T) {
	env := newEnv(t)
	before := account(t, env, "editor@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", before.ID)
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"last_name": "Changed"}); w.Code != http.StatusOK {
		t.Fatalf("update: %d %v", w.Code, out)
	}
	after := account(t, env, "editor@test.dev")
	if after.LastName != "Changed" || after.FirstName != before.FirstName || after.Role != before.Role || !after.IsActive {
		t.Errorf("before %+v\nafter  %+v", before, after)
	}
	if w, _ := doJSON(t, env, "PUT", path, env.admin, map[string]string{"email": " "}); w.Code != http.StatusBadRequest {
		t.Errorf("an emptied email: %d, want 400", w.Code)
	}
}

func TestATimeZoneIsChosenByItsOwnAccount(t *testing.T) {
	env := newEnv(t)
	own := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	for _, c := range []struct {
		who, session, sent string
		status             int
		want               string
	}{
		{"the account itself", env.editor, "America/Argentina/Buenos_Aires", http.StatusOK, "America/Argentina/Buenos_Aires"},
		{"a name that cannot be one", env.editor, "In the west", http.StatusBadRequest, "America/Argentina/Buenos_Aires"},
		{"a superuser", env.admin, "Europe/Kyiv", http.StatusOK, "America/Argentina/Buenos_Aires"},
		{"back to that of the browser", env.editor, "", http.StatusOK, ""},
	} {
		if w, out := doJSON(t, env, "PUT", own, c.session, map[string]string{"time_zone": c.sent}); w.Code != c.status {
			t.Errorf("%s: %d %v, want %d", c.who, w.Code, out, c.status)
		}
		_, me := doJSON(t, env, "GET", "/admin/api/me", env.editor, nil)
		if got := me["user"].(map[string]any)["time_zone"]; got != c.want {
			t.Errorf("after %s has sent %q the zone is %v, want %q", c.who, c.sent, got, c.want)
		}
		_, form := doJSON(t, env, "GET", own, c.session, nil)
		if got, offered := formValues(form)["time_zone"]; offered != (c.session == env.editor) || got != "" && got != c.want {
			t.Errorf("%s: the form has %q (offered: %v)", c.who, got, offered)
		}
	}
}

func TestSuperuserCheckboxIsForSuperusers(t *testing.T) {
	env := newEnv(t)
	manager := addAccount(t, env, "manager@test.dev", rbac.RoleAdmin)
	editor := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	own := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "admin@test.dev"))

	for _, c := range []struct {
		name, path, session string
		want                bool
	}{
		{"a superuser creating an account", "/admin/api/users/new", env.admin, true},
		{"a superuser editing an ordinary account", editor, env.admin, true},
		{"a superuser on their own account", own, env.admin, false},
		{"a manager creating an account", "/admin/api/users/new", manager, false},
		{"a manager editing an account", editor, manager, false},
	} {
		_, out := doJSON(t, env, "GET", c.path, c.session, nil)
		if _, got := formValues(out)["is_superuser"]; got != c.want {
			t.Errorf("%s: checkbox offered = %v, want %v", c.name, got, c.want)
		}
	}

	_, form := doJSON(t, env, "GET", editor, env.admin, nil)
	vals := formValues(form)
	vals["is_superuser"] = "true"
	if w, out := doJSON(t, env, "PUT", editor, env.admin, vals); w.Code != http.StatusOK {
		t.Fatalf("promote: %d %v", w.Code, out)
	}
	if !account(t, env, "editor@test.dev").IsSuperuser {
		t.Error("the ticked checkbox did not make a superuser")
	}
}

func TestTheAccountFormOffersOnlyWhatTheCallerMayChange(t *testing.T) {
	env := newEnv(t)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermUserView, rbac.PermUserManage)
	addAccount(t, env, "colleague@test.dev", rbac.RoleViewer)
	colleague := account(t, env, "colleague@test.dev").ID
	offers := func(session string, id uint, field string) bool {
		t.Helper()
		w, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/users/%v", id), session, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("account %v: %d", id, w.Code)
		}
		return slices.ContainsFunc(out["fields"].([]any), func(f any) bool { return f.(map[string]any)["name"] == field })
	}
	manager, boss := account(t, env, "editor@test.dev").ID, account(t, env, "admin@test.dev").ID
	for _, tc := range []struct {
		who, session string
		id           uint
		field        string
		want         bool
	}{
		{"a manager, on a colleague", env.editor, colleague, "role", true},
		{"a manager, on a colleague", env.editor, colleague, "password", false},
		{"a manager, on the own account", env.editor, manager, "role", false},
		{"a manager, on the own account", env.editor, manager, "password", true},
		{"a superuser, on a colleague", env.admin, colleague, "password", true},
		{"a superuser, on the own account", env.admin, boss, "role", false},
	} {
		if got := offers(tc.session, tc.id, tc.field); got != tc.want {
			t.Errorf("%s: %s is offered: %v", tc.who, tc.field, got)
		}
	}
}
