package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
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
	if w.Code != http.StatusBadRequest || out["error"] != "Another account already uses that email." {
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
