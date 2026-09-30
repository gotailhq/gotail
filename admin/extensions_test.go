package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

// TestExtensionRouteIsGuarded: a route an extension mounts answers behind the
// admin's own session and permission handling.
func TestExtensionRouteIsGuarded(t *testing.T) {
	env := newEnv(t)
	env.server.HandleExtension("charts", rbac.Perm("charts:view"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))

	if w, _ := doJSON(t, env, "GET", "/admin/api/ext/charts/sales", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("with no session: %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/ext/charts/sales", env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("without the permission: %d, want 403", w.Code)
	}
	w, body := doJSON(t, env, "GET", "/admin/api/ext/charts/sales", env.admin, nil)
	if w.Code != http.StatusOK || body["ok"] != true {
		t.Errorf("as a superuser: %d %v, want 200 and the answer", w.Code, body)
	}

	// The path without the trailing slash is the same route.
	if w, _ := doJSON(t, env, "GET", "/admin/api/ext/charts", env.admin, nil); w.Code != http.StatusOK {
		t.Errorf("the bare route: %d, want 200", w.Code)
	}
}
