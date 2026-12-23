package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

// A group that may not see a section must not be able to list it either. The choosers
// read these lists too, so embedding needs the view permission.
func TestSectionReadsNeedTheViewPermission(t *testing.T) {
	env := newEnv(t)

	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageEdit, rbac.PermSnippetCreate)
	tok := env.editor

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
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", tok, nil); w.Code != http.StatusOK {
		t.Errorf("page:view did not open the page list: %d", w.Code)
	}
	// The new form needs snippet:create, not snippet:view.
	if w, _ := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/new", tok, nil); w.Code != http.StatusOK {
		t.Errorf("snippet:create could not open the new form: %d", w.Code)
	}
}

func TestSeeingTheMediaIsNotChangingIt(t *testing.T) {
	env := newEnv(t)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermMediaView)
	for request, want := range map[string]int{
		"GET /admin/api/media":              http.StatusOK,
		"GET /admin/api/documents":          http.StatusOK,
		"POST /admin/api/media/upload":      http.StatusForbidden,
		"POST /admin/api/documents/upload":  http.StatusForbidden,
		"PUT /admin/api/media/99999":        http.StatusForbidden,
		"DELETE /admin/api/media/99999":     http.StatusForbidden,
		"DELETE /admin/api/documents/99999": http.StatusForbidden,
	} {
		method, path, _ := strings.Cut(request, " ")
		if w, _ := doJSON(t, env, method, path, env.editor, nil); w.Code != want {
			t.Errorf("%s = %d, want %d", request, w.Code, want)
		}
	}
}

func TestSeeingTheAccountsIsNotChangingThem(t *testing.T) {
	env := newEnv(t)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermUserView)
	_, out := doJSON(t, env, "GET", "/admin/api/users", env.editor, nil)
	rows, _ := out["users"].([]any)
	if len(rows) < 2 {
		t.Fatalf("user:view does not list the accounts: %v", out)
	}
	for _, row := range rows {
		u := row.(map[string]any)
		path := fmt.Sprint("/admin/api/users/", u["id"])
		w, out := doJSON(t, env, "GET", path, env.editor, nil)
		detail, _ := out["user"].(map[string]any)
		own := u["email"] == "editor@test.dev"
		if w.Code != http.StatusOK || detail["can_edit"] != own {
			t.Errorf("%s: %d, can_edit %v, want %v", u["email"], w.Code, detail["can_edit"], own)
		}
		if w, _ := doJSON(t, env, "PUT", path, env.editor, map[string]string{"first_name": "X"}); (w.Code == http.StatusOK) != own {
			t.Errorf("changing %s: %d", u["email"], w.Code)
		}
	}
}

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
