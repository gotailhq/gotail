package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

// TestSectionReadsNeedTheViewPermission: a group's view permission is what makes
// a section visible. It used to gate nothing — the libraries and snippets could
// be listed and opened by any account with admin:access — so a group configured
// not to see content could still browse all of it.
//
// The choosers read these same lists, which is why an account that embeds
// snippets or images needs the matching view permission. The three built-in
// groups all have them, so this is about custom groups.
func TestSectionReadsNeedTheViewPermission(t *testing.T) {
	env := newEnv(t)

	// A group that may edit pages and create snippets, but see neither library.
	if w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "app-users", "display_name": "App users",
		"permissions": []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key()},
	}); w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("create group: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "PUT", "/admin/api/roles/app-users", env.admin, map[string]any{
		"name": "app-users", "display_name": "App users",
		"permissions": []string{
			rbac.PermAdminAccess.Key(),
			rbac.PermPageView.Key(), rbac.PermPageEdit.Key(),
			rbac.PermSnippetCreate.Key(),
		},
	}); w.Code != http.StatusOK {
		t.Fatalf("update group: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "app@test.dev", "password": "pw-app", "role": "app-users", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create account: %d %v", w.Code, out)
	}
	tok := signIn(t, env, "app@test.dev", "pw-app")
	if tok == "" {
		t.Fatal("the account cannot sign in")
	}

	// Everything the group may not see is refused.
	for _, path := range []string{
		"/admin/api/media",
		"/admin/api/media/1",
		"/admin/api/documents",
		"/admin/api/documents/1",
		"/admin/api/snippets/test_authors",
		"/admin/api/snippets/test_authors/1",
		"/admin/api/snippets/test_authors/1/revisions",
		"/admin/api/snippet-types",
	} {
		if w, _ := doJSON(t, env, "GET", path, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("GET %s = %d, want 403 without that section's view permission", path, w.Code)
		}
	}
	// What the group may do still works: it holds page:view.
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", tok, nil); w.Code != http.StatusOK {
		t.Errorf("page:view did not open the page list: %d", w.Code)
	}
	// Creating a snippet needs snippet:create, not snippet:view, so the form is
	// reachable — the new route asks for what it takes to use it.
	if w, _ := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/new", tok, nil); w.Code != http.StatusOK {
		t.Errorf("snippet:create could not open the new form: %d", w.Code)
	}
}

// TestBuiltInGroupsCanStillUseTheLibraries: the fix would be a trap if the
// groups that ship could no longer reach the choosers they embed from. Editor,
// moderator and viewer all hold the view permissions.
func TestBuiltInGroupsCanStillUseTheLibraries(t *testing.T) {
	env := newEnv(t)

	editor := signIn(t, env, "editor@test.dev", "pw-editor")
	if editor == "" {
		t.Fatal("editor cannot sign in")
	}
	for _, path := range []string{
		"/admin/api/media", "/admin/api/documents", "/admin/api/snippets/test_authors",
		"/admin/api/snippet-types", "/admin/api/pages",
	} {
		if w, out := doJSON(t, env, "GET", path, editor, nil); w.Code != http.StatusOK {
			t.Errorf("GET %s as an editor = %d %v, want 200", path, w.Code, out)
		}
	}
}
