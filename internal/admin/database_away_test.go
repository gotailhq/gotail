package admin_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestDatabaseThatIsAwayForAMoment(t *testing.T) {
	env := newEnv(t)
	env.server.SetSetupToken("setup")
	var log bytes.Buffer
	env.server.Logger = slog.New(slog.NewTextHandler(&log, nil))
	rename := func(from, to string) {
		t.Helper()
		if err := env.db.Exec("ALTER TABLE " + from + " RENAME TO " + to).Error; err != nil {
			t.Fatal(err)
		}
	}
	signIn := map[string]string{"email": "admin@test.dev", "password": "pw-admin"}
	for _, table := range []string{"gotail_users", "gotail_sessions"} {
		rename(table, "away")
		log.Reset()
		for range 8 {
			if w, out := doJSON(t, env, "POST", "/admin/api/login", "", signIn); w.Code != http.StatusServiceUnavailable {
				t.Fatalf("signing in without %s: %d %v", table, w.Code, out)
			}
		}
		for _, request := range []string{"GET me", "GET pages", "PUT settings/test_site_settings", "POST logout"} {
			method, path, _ := strings.Cut(request, " ")
			w, out := doJSON(t, env, method, "/admin/api/"+path, env.admin, map[string]string{})
			if w.Code != http.StatusServiceUnavailable || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s without %s: %d %v", request, table, w.Code, out)
			}
		}
		rename("away", table)
		release, done := startStaleRequest(t, env, "PUT", "/admin/api/settings/test_site_settings", env.admin, "{}")
		rename(table, "away")
		release()
		if code := <-done; code != http.StatusServiceUnavailable {
			t.Errorf("a form that is half here without %s: %d", table, code)
		}
		if !strings.Contains(log.String(), table) {
			t.Errorf("the log does not say what is wrong: %s", &log)
		}
		if table == "gotail_users" {
			if w, out := doJSON(t, env, "POST", "/admin/api/setup", "", map[string]string{"token": "setup"}); w.Code != http.StatusServiceUnavailable {
				t.Errorf("setup without accounts: %d %v", w.Code, out)
			}
		}
		rename("away", table)
		if w, out := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil); w.Code != http.StatusOK {
			t.Errorf("the session is gone afterwards: %d %v", w.Code, out)
		}
		if w, out := doJSON(t, env, "POST", "/admin/api/login", "", signIn); w.Code != http.StatusOK {
			t.Errorf("signing in afterwards: %d %v", w.Code, out)
		}
	}
}
