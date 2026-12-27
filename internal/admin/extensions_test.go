package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/rbac"
)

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

func TestExtensionRouteForOneMethod(t *testing.T) {
	env := newEnv(t)
	sent := 0
	env.server.HandleExtension("POST newsletter", rbac.PermPageView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent++ }))
	for _, c := range []struct {
		method string
		want   int
	}{{"GET", 404}, {"POST", 200}, {"PUT", 404}} {
		if w, _ := doJSON(t, env, c.method, "/admin/api/ext/newsletter", env.admin, nil); w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.method, w.Code, c.want)
		}
	}
	if sent != 1 {
		t.Errorf("the newsletter was sent %d times", sent)
	}
}

func TestAnUnknownAddressOfTheAPI(t *testing.T) {
	env := newEnv(t)
	for _, path := range []string{"/admin/api/", "/admin/api/nope", "/admin/api/ext/nope"} {
		if w, body := doJSON(t, env, "GET", path, env.admin, nil); w.Code != http.StatusNotFound || body["error"] == nil {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestARouteThatCannotBeIsNamed(t *testing.T) {
	env := newEnv(t)
	for name, perm := range map[string]rbac.Perm{"GET tides/today": rbac.PermPageView, "": rbac.PermPageView, "POST tides": ""} {
		func() {
			defer func() {
				if why := fmt.Sprint(recover()); !strings.Contains(why, fmt.Sprintf("RegisterAdminRoute(%q)", name)) {
					t.Errorf("%q: %s", name, why)
				}
			}()
			env.server.HandleExtension(name, perm, http.NotFoundHandler())
		}()
	}
}
