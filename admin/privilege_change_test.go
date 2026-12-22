package admin_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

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
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess)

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

	if w, _ := doJSON(t, env, "GET", "/admin/api/users/new", session, nil); w.Code == http.StatusOK {
		t.Errorf("a viewer may still add accounts: %d", w.Code)
	}
}

// setGroup moves an account to a new group that holds perms.
func setGroup(t *testing.T, env *testEnv, email string, perms ...rbac.Perm) {
	t.Helper()
	name := fmt.Sprintf("group-%d", time.Now().UnixNano())
	if err := rbac.NewStore(env.db, env.enforcer).CreateRole(rbac.Role{Name: name}, perms); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Model(&auth.User{}).Where("email = ?", email).Update("role", name).Error; err != nil {
		t.Fatal(err)
	}
}

func TestLeavingAGroupReachesEveryInstance(t *testing.T) {
	first := newEnv(t)
	second := *first
	second.enforcer = rbac.NewEnforcer()
	second.restart(t)
	pages := func() int {
		w, _ := doJSON(t, &second, "GET", "/admin/api/pages", first.editor, nil)
		return w.Code
	}
	if code := pages(); code != http.StatusOK {
		t.Fatalf("an editor cannot list pages: %d", code)
	}
	id := accountID(t, first, "editor@test.dev")
	if w, _ := doJSON(t, first, "PUT", fmt.Sprintf("/admin/api/users/%d", id), first.admin, map[string]string{
		"email": "editor@test.dev", "role": "", "is_active": "1",
	}); w.Code != http.StatusOK {
		t.Fatalf("remove the group: %d %s", w.Code, w.Body)
	}
	if code := pages(); code != http.StatusForbidden {
		t.Errorf("the other instance answers %d to an account without a group, want 403", code)
	}
}
