package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

func setSuperuser(t *testing.T, env *testEnv, email string, value bool) {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	u.Base().IsSuperuser = value
	if err := auth.NewUserStore(env.db).Save(t.Context(), u); err != nil {
		t.Fatal(err)
	}
}

// setActive writes the flag without ending the account's sessions.
func setActive(t *testing.T, env *testEnv, email string, value bool) {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	u.Base().IsActive = value
	if err := auth.NewUserStore(env.db).Save(t.Context(), u); err != nil {
		t.Fatal(err)
	}
}

// A demoted superuser must lose access on the next request, not when the session expires:
// a remembered one lives for a month.
func TestDemotingASuperuserEndsTheirAccessAtOnce(t *testing.T) {
	env := newEnv(t)
	setSuperuser(t, env, "editor@test.dev", true)
	key := userKey(t, env, "editor@test.dev")

	session := signIn(t, env, "editor@test.dev", "pw-editor")

	_, me := doJSON(t, env, "GET", "/admin/api/me", session, nil)
	user, _ := me["user"].(map[string]any)
	if user["is_superuser"] != true {
		t.Fatalf("the session does not report the superuser flag: %v", user)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/users", session, nil); w.Code != http.StatusOK {
		t.Fatalf("a superuser should list accounts: %d", w.Code)
	}

	setSuperuser(t, env, "editor@test.dev", false)
	env.enforcer.SetRole(key, rbac.RoleViewer)

	_, me = doJSON(t, env, "GET", "/admin/api/me", session, nil)
	user, _ = me["user"].(map[string]any)
	if user["is_superuser"] == true {
		t.Errorf("a demoted account's session still reports is_superuser: %v", user)
	}

	// The viewer group has no user:manage, so only the superuser flag allowed this.
	w, out := doJSON(t, env, "GET", "/admin/api/users", session, nil)
	if w.Code == http.StatusOK {
		t.Errorf("a demoted account still manages accounts: %d %v", w.Code, out)
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("refusal was %d, want 403", w.Code)
	}
}

func TestDeactivatingAnAccountEndsItsAccessAtOnce(t *testing.T) {
	env := newEnv(t)
	session := signIn(t, env, "editor@test.dev", "pw-editor")
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", session, nil); w.Code != http.StatusOK {
		t.Fatalf("the session should work before deactivation: %d", w.Code)
	}

	setActive(t, env, "editor@test.dev", false)

	if w, out := doJSON(t, env, "GET", "/admin/api/me", session, nil); w.Code == http.StatusOK {
		t.Errorf("a deactivated account still uses its session: %d %v", w.Code, out)
	}
}

func TestChangingAGroupTakesEffectAtOnce(t *testing.T) {
	env := newEnv(t)
	setSuperuser(t, env, "editor@test.dev", true)
	session := signIn(t, env, "editor@test.dev", "pw-editor")

	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), "editor@test.dev")
	if err != nil {
		t.Fatal(err)
	}
	u.Base().IsSuperuser = false
	u.Base().Role = "viewer"
	if err := auth.NewUserStore(env.db).Save(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	env.enforcer.SetRole(userKey(t, env, "editor@test.dev"), "viewer")

	if w, _ := doJSON(t, env, "GET", "/admin/api/users", session, nil); w.Code == http.StatusOK {
		t.Errorf("a viewer still lists accounts: %d", w.Code)
	}
}

func userKey(t *testing.T, env *testEnv, email string) string {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return rbac.UserKey(u.Base().ID)
}
