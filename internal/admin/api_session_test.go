package admin_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gotail.org/core/auth"
)

func cookieNamed(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s cookie in the response", name)
	return nil
}

// Over HTTPS the cookie must be Secure, so that it is never sent in the clear. Over plain
// HTTP it must not be, because the browser would not send it back.
func TestSessionCookieSecureFollowsTheDeployment(t *testing.T) {
	env := newEnv(t)

	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	if c := cookieNamed(t, w, auth.SessionCookieName); c.Secure {
		t.Error("a plain-HTTP deployment wrote a Secure cookie, which would never be returned")
	}
	c := cookieNamed(t, w, auth.SessionCookieName)
	if !c.HttpOnly {
		t.Error("the session cookie is not HttpOnly")
	}

	env.server.SecureCookies = true
	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in over HTTPS: %d %s", w.Code, w.Body.String())
	}
	if c := cookieNamed(t, w, auth.SessionCookieName); !c.Secure {
		t.Error("an HTTPS deployment did not mark the session cookie Secure")
	}

	// The clearing cookie carries the same attributes as the one it clears.
	w, _ = doJSON(t, env, "POST", "/admin/api/logout", env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("sign-out: %d", w.Code)
	}
	cleared := cookieNamed(t, w, auth.SessionCookieName)
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Errorf("the sign-out cookie does not clear anything: %+v", cleared)
	}
	if !cleared.Secure {
		t.Error("the clearing cookie is not Secure while the cookie it clears is")
	}
	if !cleared.HttpOnly || cleared.SameSite != http.SameSiteLaxMode {
		t.Errorf("the clearing cookie does not match the one it clears: %+v", cleared)
	}
}

// Without HTTPS the browser would drop the cookie, and the sign-in screen would come back without a word.
func TestSigningInWithoutHTTPSSaysWhereToGo(t *testing.T) {
	env := newEnv(t)
	env.server.Pages.SetBaseURL("https://harbour.test/")
	signIn := func(origin string) (int, any) {
		t.Helper()
		body := strings.NewReader(`{"email": "admin@test.dev", "password": "pw-admin"}`)
		_, host, _ := strings.Cut(cmp.Or(origin, "https://harbour.test"), "://")
		r := httptest.NewRequest("POST", "http://"+host+"/admin/api/login", body) // a proxy takes HTTPS away
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w, out := httptest.NewRecorder(), map[string]any{}
		env.server.Handler().ServeHTTP(w, r)
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out["error"]
	}
	const old = "http://192.0.2.7"
	if code, _ := signIn(old); code != http.StatusOK {
		t.Errorf("a site without HTTPS: %d", code)
	}
	env.server.SecureCookies = true
	if code, why := signIn(old); code != http.StatusBadRequest || why != "Signing in needs HTTPS. Go to https://harbour.test/admin/." {
		t.Errorf("at the old address: %d %v", code, why)
	}
	for _, origin := range []string{"https://harbour.test", "http://localhost:8080", "http://sea.localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080", ""} {
		if code, why := signIn(origin); code != http.StatusOK {
			t.Errorf("from %q: %d %v", origin, code, why)
		}
	}
}

// The box sets the lifetime of the session and of the cookie together.
func TestLoginRememberMe(t *testing.T) {
	env := newEnv(t)

	// Without Max-Age the cookie ends with the browser.
	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	if c := cookieNamed(t, w, auth.SessionCookieName); c.MaxAge != 0 {
		t.Errorf("a plain sign-in wrote Max-Age %d, want a browser-session cookie", c.MaxAge)
	}

	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin", "remember": "1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("remembered sign-in: %d %s", w.Code, w.Body.String())
	}
	remembered := cookieNamed(t, w, auth.SessionCookieName)
	if want := int(auth.RememberedSessionTTL.Seconds()); remembered.MaxAge != want {
		t.Errorf("remembered cookie Max-Age = %d, want %d", remembered.MaxAge, want)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", remembered.Value, nil); w.Code != http.StatusOK {
		t.Errorf("the remembered session does not resolve: %d", w.Code)
	}

	var stored struct {
		ExpiresAt time.Time
	}
	if err := env.db.Table("gotail_sessions").Where("remembered = ?", true).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if d := time.Until(stored.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("the remembered session is stored with %v left, want about 30 days", d)
	}

	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin", "remember": "",
	})
	if c := cookieNamed(t, w, auth.SessionCookieName); c.MaxAge != 0 {
		t.Errorf("an unticked box wrote Max-Age %d", c.MaxAge)
	}
}

func TestSessionSurvivesRestart(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("signed-in before the restart: %d %s", w.Code, w.Body.String())
	}
	if user, _ := out["user"].(map[string]any); user["email"] != "admin@test.dev" {
		t.Fatalf("signed in as %v", user["email"])
	}

	env.restart(t)

	w, out = doJSON(t, env, "GET", "/admin/api/me", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("the session did not survive the restart: %d %s", w.Code, w.Body.String())
	}
	if user, _ := out["user"].(map[string]any); user["email"] != "admin@test.dev" {
		t.Errorf("after the restart the session is %v", user["email"])
	}

	if w, _ := doJSON(t, env, "POST", "/admin/api/logout", env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("sign-out after the restart: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a signed-out session still resolves: %d", w.Code)
	}
}

func TestDeactivatedAccountLosesSessionAcrossRestart(t *testing.T) {
	env := newEnv(t)

	if w, _ := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "temp@test.dev", "password": "pw-temp-123", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create account: %d %s", w.Code, w.Body.String())
	}
	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "temp@test.dev", "password": "pw-temp-123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign in as the new account: %d %s", w.Code, w.Body.String())
	}
	temp := sessionCookie(t, w)

	user, _ := out["user"].(map[string]any)
	id := fmt.Sprint(user["id"])
	if id == "" || id == "<nil>" {
		t.Fatalf("no user id in the sign-in response: %s", w.Body.String())
	}

	w, _ = doJSON(t, env, "PUT", "/admin/api/users/"+id, env.admin, map[string]string{
		"email": "temp@test.dev", "first_name": "", "last_name": "", "role": "",
		"is_active": "", "password": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("deactivate: %d %s", w.Code, w.Body.String())
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", temp, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated account's session still resolves: %d", w.Code)
	}

	env.restart(t)
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", temp, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated account's session came back after a restart: %d", w.Code)
	}

	// The session is deleted, not merely ignored.
	var rows int64
	if err := env.db.Model(&auth.User{}).Where("email = ?", "temp@test.dev").Count(&rows).Error; err != nil || rows != 1 {
		t.Fatalf("the account itself = %d rows, err %v", rows, err)
	}
	var sessions int64
	if err := env.db.Table("gotail_sessions").Count(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if sessions != 2 { // the fixture's admin and editor, and not the temp account
		t.Errorf("stored sessions = %d, want the fixture's 2", sessions)
	}
}
