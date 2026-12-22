package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// user:manage must not grant the superuser flag or set another account's password: either
// one would be a way to take the site over. "boss" holds it and is not a superuser.
func TestSuperuserAccessIsASuperuserOnlyAct(t *testing.T) {
	env := newEnv(t)
	editorID := accountID(t, env, "editor@test.dev")

	w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "boss@test.dev", "password": "pw-boss-1",
		"role": rbac.RoleAdmin, "is_active": "1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create boss: %d %v", w.Code, out)
	}
	boss := signIn(t, env, "boss@test.dev", "pw-boss-1")
	if boss == "" {
		t.Fatal("boss cannot sign in")
	}

	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), boss, map[string]string{
		"email": "editor@test.dev", "first_name": "Renamed",
		"role": rbac.RoleViewer, "is_active": "1",
	}); w.Code != http.StatusOK {
		t.Fatalf("user:manage could not edit an account: %d %v", w.Code, out)
	}

	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), boss, map[string]string{
		"email": "editor@test.dev", "role": rbac.RoleAdmin, "is_active": "1", "is_superuser": "1",
	}); w.Code != http.StatusForbidden {
		t.Errorf("user:manage promoted another account: %d %v, want 403", w.Code, out)
	}
	// Two guards refuse this, with different codes. Either will do.
	bossID := accountID(t, env, "boss@test.dev")
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", bossID), boss, map[string]string{
		"email": "boss@test.dev", "role": rbac.RoleAdmin, "is_active": "1", "is_superuser": "1",
	}); w.Code != http.StatusForbidden && w.Code != http.StatusBadRequest {
		t.Errorf("user:manage promoted itself: %d %v, want a refusal", w.Code, out)
	}
	var after auth.User
	if err := env.db.Where("email = ?", "boss@test.dev").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.IsSuperuser {
		t.Error("boss ended up a superuser anyway")
	}

	if w, out := doJSON(t, env, "POST", "/admin/api/users", boss, map[string]string{
		"email": "minted@test.dev", "password": "pw-minted", "role": rbac.RoleAdmin,
		"is_active": "1", "is_superuser": "1",
	}); w.Code != http.StatusForbidden {
		t.Errorf("user:manage created a superuser: %d %v, want 403", w.Code, out)
	}

	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), boss, map[string]string{
		"email": "editor@test.dev", "role": rbac.RoleViewer, "is_active": "1", "password": "taken-over",
	}); w.Code != http.StatusForbidden {
		t.Errorf("user:manage set another account's password: %d %v, want 403", w.Code, out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "editor@test.dev", "password": "taken-over",
	}); w.Code == http.StatusOK {
		t.Error("the refused password change went through anyway")
	}
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", bossID), boss, map[string]string{
		"email": "boss@test.dev", "first_name": "Boss", "last_name": "Account",
		"role": rbac.RoleAdmin, "is_active": "1", "password": "pw-boss-2",
	}); w.Code != http.StatusOK {
		t.Fatalf("a user could not change their own password: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "boss@test.dev", "password": "pw-boss-2",
	}); w.Code != http.StatusOK {
		t.Error("the new password does not work")
	}

	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), env.admin, map[string]string{
		"email": "editor@test.dev", "role": rbac.RoleAdmin, "is_active": "1", "is_superuser": "1",
	}); w.Code != http.StatusOK {
		t.Fatalf("a superuser could not promote: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), env.admin, map[string]string{
		"email": "editor@test.dev", "role": rbac.RoleAdmin, "is_active": "1", "password": "set-by-superuser",
	}); w.Code != http.StatusOK {
		t.Fatalf("a superuser could not set a password: %d %v", w.Code, out)
	}
}
