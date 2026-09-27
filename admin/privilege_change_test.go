package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// setSuperuser writes the flag straight through the account store, the way the
// toggle endpoint does.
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

// setActive writes the active flag the same way.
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

// TestDemotingASuperuserEndsTheirAccessAtOnce is the case that matters when access
// has to be taken away: the session of a demoted superuser must stop acting like a
// superuser on its very next request, not at its expiry. A "remember me" session
// can live for a month, so an expiry-bounded window is not one anyone would accept.
//
// The permission used to tell the two apart is user:manage, which the viewer group
// does not hold. It has to be a permission the demoted group lacks: the viewer
// group does read the audit log, so that would have proved nothing.
func TestDemotingASuperuserEndsTheirAccessAtOnce(t *testing.T) {
	env := newEnv(t)
	setSuperuser(t, env, "editor@test.dev", true)
	key := userKey(t, env, "editor@test.dev")

	session := signIn(t, env, "editor@test.dev", "pw-editor")

	// While a superuser: the session says so, and it may manage accounts.
	_, me := doJSON(t, env, "GET", "/admin/api/me", session, nil)
	user, _ := me["user"].(map[string]any)
	if user["is_superuser"] != true {
		t.Fatalf("the session does not report the superuser flag: %v", user)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/users", session, nil); w.Code != http.StatusOK {
		t.Fatalf("a superuser should list accounts: %d", w.Code)
	}

	// Access is reduced, exactly as the admin does it: the stored flag goes and the
	// enforcer is told the account's group.
	setSuperuser(t, env, "editor@test.dev", false)
	env.enforcer.SetRole(key, rbac.RoleViewer)

	// The session must describe the account as it is now, on the next request.
	_, me = doJSON(t, env, "GET", "/admin/api/me", session, nil)
	user, _ = me["user"].(map[string]any)
	if user["is_superuser"] == true {
		t.Errorf("a demoted account's session still reports is_superuser: %v", user)
	}

	// And the permission it held only as a superuser is gone.
	w, out := doJSON(t, env, "GET", "/admin/api/users", session, nil)
	if w.Code == http.StatusOK {
		t.Errorf("a demoted account still manages accounts: %d %v", w.Code, out)
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("refusal was %d, want 403", w.Code)
	}
}

// TestDeactivatingAnAccountEndsItsAccessAtOnce: an account that has been switched
// off must stop working immediately, whatever path switched it off.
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

// TestChangingAGroupTakesEffectAtOnce: permissions come from the account's group,
// so moving someone to a group with less access has to bite on the session they
// already hold.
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

	// A viewer may not manage users.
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
