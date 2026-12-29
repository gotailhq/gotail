package admin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bytes"
	"gorm.io/gorm"
	"gotail.org/core/auth"
	"log/slog"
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

// An editor presses Save and closes the tab, and a hook of the model panics.
func TestAPanicIsLoggedWhenTheBrowserHasLeft(t *testing.T) {
	env := newEnv(t)
	var log bytes.Buffer
	env.server.Logger = slog.New(slog.NewTextHandler(&log, nil))
	ctx, leave := context.WithCancel(context.Background())
	if err := env.db.Callback().Create().Before("gorm:create").Register("test:panic", func(tx *gorm.DB) {
		if tx.Statement.Table == "test_authors" {
			leave()
			panic("a nil map in the project")
		}
	}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/admin/api/snippets/test_authors", strings.NewReader(`{"name":"Ada"}`)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	env.server.Handler().ServeHTTP(httptest.NewRecorder(), r)
	if !strings.Contains(log.String(), "a nil map in the project") {
		t.Errorf("the log says %q", log.String())
	}
}
