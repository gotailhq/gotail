package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// viewerCookie signs in an account in the built-in viewer group: it may read
// (snippet:view, among others) and holds no write permission, so it is the
// account a read-only check is written against.
func viewerCookie(t *testing.T, env *testEnv) string {
	t.Helper()
	u := &auth.User{Email: "viewer@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleViewer}
	if err := env.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.enforcer.SetRole(rbac.UserKey(u.ID), rbac.RoleViewer); err != nil {
		t.Fatal(err)
	}
	tok, err := env.sessions.Create(u.ID, u.Email, false)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// TestSnippetRevisionsFlow covers the history a snippet gets: a revision per
// save, a diff, and a restore — the same shape pages have, minus the draft
// state (a snippet edit is live as soon as it is saved).
func TestSnippetRevisionsFlow(t *testing.T) {
	env := newEnv(t)

	// Unauthenticated access is rejected.
	if w, _ := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/1/revisions", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth revisions: %d", w.Code)
	}

	// Creating a snippet starts its history.
	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Jane", "bio": "Writer"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(out["id"])
	base := "/admin/api/snippets/test_authors/" + id

	w, out = doJSON(t, env, "GET", base+"/revisions", env.admin, nil)
	rows, _ := out["revisions"].([]any)
	if len(rows) != 1 {
		t.Fatalf("after create: %d revisions, want 1", len(rows))
	}

	// Two saves: one changed the name, one changed nothing.
	if w, _ := doJSON(t, env, "PUT", base, env.admin, map[string]string{"name": "Janet", "bio": "Writer"}); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if w, _ := doJSON(t, env, "PUT", base, env.admin, map[string]string{"name": "Janet", "bio": "Writer"}); w.Code != http.StatusOK {
		t.Fatalf("re-save: %d %s", w.Code, w.Body.String())
	}

	w, out = doJSON(t, env, "GET", base+"/revisions", env.admin, nil)
	rows, _ = out["revisions"].([]any)
	if len(rows) != 2 {
		t.Fatalf("after two saves: %d revisions, want 2 (an identical save records nothing)", len(rows))
	}
	newest := rows[0].(map[string]any)
	oldest := rows[1].(map[string]any)
	if got := fmt.Sprint(newest["created_by"]); got != "Admin User" {
		t.Errorf("author = %q", got)
	}
	if got := fmt.Sprint(newest["status"]); got != "published" {
		t.Errorf("status = %q, want published (a snippet save is live)", got)
	}
	newestID := fmt.Sprint(newest["id"])
	if fmt.Sprint(out["latest_revision_id"]) != newestID {
		t.Errorf("latest_revision_id = %v, newest = %v", out["latest_revision_id"], newestID)
	}

	// The pair diff names the field that changed.
	w, out = doJSON(t, env, "GET", base+"/revisions/diff?from="+fmt.Sprint(oldest["id"])+"&to="+newestID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}
	fields, _ := out["fields"].([]any)
	if len(fields) != 1 || fmt.Sprint(fields[0].(map[string]any)["field"]) != "name" {
		t.Fatalf("diff fields = %v", fields)
	}
	// Diff values are raw JSON, which is what the revisions screen renders.
	if got := fmt.Sprint(fields[0].(map[string]any)["old"]); got != `"Jane"` {
		t.Errorf("diff old = %q, want %q", got, `"Jane"`)
	}

	// Comparing the oldest revision with the current row: restoring it would
	// change the name back.
	w, out = doJSON(t, env, "GET", base+"/revisions/"+fmt.Sprint(oldest["id"])+"/compare", env.admin, nil)
	if w.Code != http.StatusOK || out["has_changes"] != true {
		t.Fatalf("compare: %d %v", w.Code, out)
	}

	// A revision of another snippet must not be readable through this one.
	if w, other := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Someone", "bio": "Else"}); w.Code == http.StatusCreated {
		w, list := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/"+fmt.Sprint(other["id"])+"/revisions", env.admin, nil)
		if w.Code == http.StatusOK {
			foreign := list["revisions"].([]any)[0].(map[string]any)["id"]
			if w, _ := doJSON(t, env, "GET", base+"/revisions/"+fmt.Sprint(foreign)+"/compare", env.admin, nil); w.Code != http.StatusBadRequest {
				t.Errorf("foreign revision compare = %d, want 400", w.Code)
			}
		}
	}

	// An unknown snippet type is a 404, not a crash.
	if w, _ := doJSON(t, env, "GET", "/admin/api/snippets/nope/1/revisions", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown type = %d, want 404", w.Code)
	}
}

// TestSnippetRevisionRestorePermissions: reading history needs snippet:view,
// restoring needs snippet:edit. The viewer group has the first and not the
// second, the editor group has both.
func TestSnippetRevisionRestorePermissions(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Jane", "bio": "Writer"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(out["id"])
	base := "/admin/api/snippets/test_authors/" + id
	if w, _ := doJSON(t, env, "PUT", base, env.admin, map[string]string{"name": "Janet", "bio": "Writer"}); w.Code != http.StatusOK {
		t.Fatalf("save: %d", w.Code)
	}

	w, out = doJSON(t, env, "GET", base+"/revisions", env.admin, nil)
	rows, _ := out["revisions"].([]any)
	oldestID := fmt.Sprint(rows[len(rows)-1].(map[string]any)["id"])

	// The editor group holds snippet:view and snippet:edit.
	if w, _ := doJSON(t, env, "GET", base+"/revisions", env.editor, nil); w.Code != http.StatusOK {
		t.Errorf("editor list = %d, want 200", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", base+"/revisions/"+oldestID+"/restore", env.editor, nil); w.Code != http.StatusOK {
		t.Fatalf("editor restore = %d, want 200: %s", w.Code, w.Body.String())
	}

	// The restore put the old content back.
	var a author
	if err := env.db.First(&a, id).Error; err != nil {
		t.Fatal(err)
	}
	if a.Name != "Jane" {
		t.Errorf("after restore name = %q, want Jane", a.Name)
	}

	// A viewer may read the history but holds no snippet:edit, so restoring is
	// refused.
	viewer := viewerCookie(t, env)
	if w, _ := doJSON(t, env, "GET", base+"/revisions", viewer, nil); w.Code != http.StatusOK {
		t.Errorf("viewer list = %d, want 200", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", base+"/revisions/"+oldestID+"/restore", viewer, nil); w.Code != http.StatusForbidden {
		t.Errorf("viewer restore = %d, want 403", w.Code)
	}
}

// TestSnippetRevisionCap: the configured per-object cap is applied as revisions
// are recorded, so a snippet saved in a loop keeps only the newest few.
func TestSnippetRevisionCap(t *testing.T) {
	env := newEnv(t)
	env.server.SetRevisionMaxPerObject(2)

	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "One", "bio": "b"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	base := "/admin/api/snippets/test_authors/" + fmt.Sprint(out["id"])
	for _, name := range []string{"Two", "Three", "Four"} {
		if w, _ := doJSON(t, env, "PUT", base, env.admin, map[string]string{"name": name, "bio": "b"}); w.Code != http.StatusOK {
			t.Fatalf("save %s: %d", name, w.Code)
		}
	}

	w, out = doJSON(t, env, "GET", base+"/revisions", env.admin, nil)
	rows, _ := out["revisions"].([]any)
	if len(rows) != 2 {
		t.Fatalf("kept %d revisions, want the configured 2", len(rows))
	}
}
