package admin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
)

func TestAnActionIsFinishedWhenTheBrowserLeaves(t *testing.T) {
	env := newEnv(t)
	id := newTestPage(t, env, "leaving")
	path := "/admin/api/pages/" + id
	versions := len(revisionsOf(t, env, path))

	gone, leave := context.WithCancel(context.Background())
	leave()
	send := func(method, path, cookie, body string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(gone)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		env.server.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}

	send("PUT", path, env.admin, `{"title":"Finished","slug":"leaving"}`)
	if _, out := doJSON(t, env, "GET", path, env.admin, nil); fieldByName(t, out, "title")["value"] != "Finished" {
		t.Errorf("the title is %v", fieldByName(t, out, "title")["value"])
	}
	if n := len(revisionsOf(t, env, path)); n != versions+1 {
		t.Errorf("%d versions, want %d", n, versions+1)
	}
	if rows, _ := auditRows(t, env, env.admin, "action=page.update"); len(rows) != 1 {
		t.Errorf("%d audit entries for the save", len(rows))
	}

	send("GET", "/admin/api/users", env.editor, "")
	if rows, _ := auditRows(t, env, env.admin, "action=access.denied"); len(rows) != 1 {
		t.Errorf("%d audit entries for the refusal", len(rows))
	}
}
