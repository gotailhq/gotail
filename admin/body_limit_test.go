package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
)

func TestRequestBodiesAreLimited(t *testing.T) {
	env := newEnv(t)
	editor := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	for name, c := range map[string]struct {
		method, path, session string
		size, want            int
	}{
		"a sign-in without a session": {"POST", "/admin/api/login", "", 1 << 20, http.StatusRequestEntityTooLarge},
		"the setup page":              {"POST", "/admin/api/setup", "", 1 << 20, http.StatusRequestEntityTooLarge},
		"a large form, signed in":     {"PUT", editor, env.admin, 4 << 20, http.StatusOK},
		"a huge form, signed in":      {"PUT", editor, env.admin, 17 << 20, http.StatusRequestEntityTooLarge},
	} {
		r := httptest.NewRequest(c.method, c.path, strings.NewReader(`{"ignored":"`+strings.Repeat("x", c.size)+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: c.session})
		w := httptest.NewRecorder()
		env.server.Handler().ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d %.200s, want %d", name, w.Code, w.Body, c.want)
		}
	}
}
