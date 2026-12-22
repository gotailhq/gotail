package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/rbac"
)

func TestDashboardShowsOnlyWhatTheAccountMaySee(t *testing.T) {
	env := newEnv(t)
	for name, c := range map[string]struct {
		perms []rbac.Perm
		want  []string
	}{
		"admin access only": {nil, nil},
		"pages":             {[]rbac.Perm{rbac.PermPageView}, []string{"live_pages", "revisions"}},
		"media":             {[]rbac.Perm{rbac.PermMediaView}, []string{"images", "documents"}},
		"snippets":          {[]rbac.Perm{rbac.PermSnippetView}, []string{"snippets"}},
	} {
		setGroup(t, env, "editor@test.dev", append(c.perms, rbac.PermAdminAccess)...)
		w, out := doJSON(t, env, "GET", "/admin/api/dashboard", env.editor, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", name, w.Code, out)
		}
		for _, key := range c.want {
			if out[key] == nil {
				t.Errorf("%s: %q is missing", name, key)
			}
			delete(out, key)
		}
		if len(out) != 0 {
			t.Errorf("%s: also sees %v", name, out)
		}
	}
}
