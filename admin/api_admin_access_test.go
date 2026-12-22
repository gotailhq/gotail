package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

// A group without admin:access may only sign in, ask who it is and sign out. That has to
// hold for the routes that name no permission of their own too.
func TestAdminAccessGate(t *testing.T) {
	env := newEnv(t)

	if w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "app-users", "display_name": "App users",
		"description": "Signs in to the project, never to the admin.",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create group: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "app@test.dev", "password": "pw-app-users", "role": "app-users", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create account: %d %v", w.Code, out)
	}

	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "app@test.dev", "password": "pw-app-users"})
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %v", w.Code, out)
	}
	tok := sessionCookie(t, w)

	// /me answers, or the admin could not say why the account is refused.
	w, out = doJSON(t, env, "GET", "/admin/api/me", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me: %d %s", w.Code, w.Body.String())
	}
	user, _ := out["user"].(map[string]any)
	if fmt.Sprint(user["role"]) != "app-users" {
		t.Errorf("me role = %v", user["role"])
	}
	for _, p := range user["permissions"].([]any) {
		if fmt.Sprint(p) == rbac.PermAdminAccess.Key() {
			t.Error("an account without admin access reports holding it")
		}
	}

	for _, path := range []string{
		"/admin/api/dashboard",
		"/admin/api/pages",
		"/admin/api/snippets/test_authors",
		"/admin/api/media",
		"/admin/api/documents",
		"/admin/api/search?q=a",
		"/admin/api/settings",
		"/admin/api/users",
	} {
		if w, _ := doJSON(t, env, "GET", path, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("GET %s = %d, want 403", path, w.Code)
		}
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", tok, map[string]string{"name": "Nope"}); w.Code != http.StatusForbidden {
		t.Errorf("POST snippets = %d, want 403", w.Code)
	}

	// The permission applies from the next request, without a new sign-in.
	if w, out := doJSON(t, env, "PUT", "/admin/api/roles/app-users", env.admin, map[string]any{
		"name": "app-users", "display_name": "App users",
		"permissions": []string{rbac.PermAdminAccess.Key()},
	}); w.Code != http.StatusOK {
		t.Fatalf("grant admin access: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil); w.Code != http.StatusOK {
		t.Errorf("granted admin access not effective: %d %v", w.Code, out)
	}
	// admin:access opens no section: each one checks its own permission.
	for _, path := range []string{"/admin/api/pages", "/admin/api/roles"} {
		if w, _ := doJSON(t, env, "GET", path, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("admin access alone opened %s: %d, want 403", path, w.Code)
		}
	}

	// Signing out stays possible, so a refusal cannot trap the session.
	if w, _ := doJSON(t, env, "POST", "/admin/api/logout", tok, nil); w.Code != http.StatusNoContent {
		t.Errorf("logout: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/dashboard", tok, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("after signing out = %d, want 401", w.Code)
	}
}
