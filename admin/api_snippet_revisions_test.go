package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// viewerCookie signs in an account that may read snippets but not write them.
func viewerCookie(t *testing.T, env *testEnv) string {
	t.Helper()
	u := &auth.User{Email: "viewer@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleViewer}
	if err := env.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	tok, err := env.sessions.Create(u.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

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
	rows, _ := out["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("kept %d revisions, want the configured 2", len(rows))
	}
}
