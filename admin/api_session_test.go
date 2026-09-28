package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/auth"
)

// cookieNamed returns the named cookie from a response.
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

// TestSessionCookieSecureFollowsTheDeployment: the session cookie is marked
// Secure when the site is served over HTTPS, so a browser never sends it in the
// clear; and it is not marked Secure on a plain-HTTP server, where a Secure cookie
// would never come back at all.
func TestSessionCookieSecureFollowsTheDeployment(t *testing.T) {
	env := newEnv(t)

	// The test server has no HTTPS base URL, so the cookie is not Secure.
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

	// Served over HTTPS, the same sign-in marks it Secure.
	env.server.SetSecureCookies(true)
	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in over HTTPS: %d %s", w.Code, w.Body.String())
	}
	if c := cookieNamed(t, w, auth.SessionCookieName); !c.Secure {
		t.Error("an HTTPS deployment did not mark the session cookie Secure")
	}

	// The cookie that clears it carries the same attributes as the one that set
	// it: a browser clearing a Secure cookie should be handed a Secure clearing
	// cookie, not one it would have refused to set itself.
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

// TestLoginRememberMe: the box decides the session's lifetime and the cookie's
// together. Remembered means the browser can be closed and reopened signed in;
// not remembered means the session ends with the browser window.
func TestLoginRememberMe(t *testing.T) {
	env := newEnv(t)

	// Without the box: a browser-session cookie, so no Max-Age at all.
	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	if c := cookieNamed(t, w, auth.SessionCookieName); c.MaxAge != 0 {
		t.Errorf("a plain sign-in wrote Max-Age %d, want a browser-session cookie", c.MaxAge)
	}

	// With it: a persistent cookie, and a row that lives for weeks.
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
	if err := env.db.Table("sessions").Where("remembered = ?", true).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if d := time.Until(stored.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("the remembered session is stored with %v left, want about 30 days", d)
	}

	// The box is "1" or "": an unticked box is not a remembered sign-in.
	w, _ = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin", "remember": "",
	})
	if c := cookieNamed(t, w, auth.SessionCookieName); c.MaxAge != 0 {
		t.Errorf("an unticked box wrote Max-Age %d", c.MaxAge)
	}
}

// TestSessionSurvivesRestart: the cookie a signed-in admin holds still
// authenticates after the process is replaced, because the session is a row in
// the database rather than something the server was holding in memory.
func TestSessionSurvivesRestart(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("signed-in before the restart: %d %s", w.Code, w.Body.String())
	}
	if user, _ := out["user"].(map[string]any); user["email"] != "admin@test.dev" {
		t.Fatalf("signed in as %v", user["email"])
	}

	// A restart: new server, new session store, same database.
	env.restart(t)

	w, out = doJSON(t, env, "GET", "/admin/api/me", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("the session did not survive the restart: %d %s", w.Code, w.Body.String())
	}
	if user, _ := out["user"].(map[string]any); user["email"] != "admin@test.dev" {
		t.Errorf("after the restart the session is %v", user["email"])
	}

	// Signing out after the restart still ends it: the row is the session, so
	// deleting the row is what ends it.
	if w, _ := doJSON(t, env, "POST", "/admin/api/logout", env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("sign-out after the restart: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a signed-out session still resolves: %d", w.Code)
	}
}

// TestDeactivatedAccountLosesSessionAcrossRestart: deactivating an account ends
// its live sessions by deleting their rows, so a restart cannot bring them back.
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

	// The row is what the cookie resolves to, so the account's id from the login
	// response is all the second request needs.
	user, _ := out["user"].(map[string]any)
	id := fmt.Sprint(user["id"])
	if id == "" || id == "<nil>" {
		t.Fatalf("no user id in the sign-in response: %s", w.Body.String())
	}

	// Deactivate: the live session ends at once...
	w, out = doJSON(t, env, "PUT", "/admin/api/users/"+id, env.admin, map[string]string{
		"email": "temp@test.dev", "first_name": "", "last_name": "", "role": "",
		"is_active": "", "password": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("deactivate: %d %s", w.Code, w.Body.String())
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", temp, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated account's session still resolves: %d", w.Code)
	}

	// ...and stays ended across a restart.
	env.restart(t)
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", temp, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated account's session came back after a restart: %d", w.Code)
	}

	// The rows are gone, not merely ignored.
	var rows int64
	if err := env.db.Model(&auth.User{}).Where("email = ?", "temp@test.dev").Count(&rows).Error; err != nil || rows != 1 {
		t.Fatalf("the account itself = %d rows, err %v", rows, err)
	}
	var sessions int64
	if err := env.db.Table("sessions").Count(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if sessions != 2 { // the fixture's admin and editor, and not the temp account
		t.Errorf("stored sessions = %d, want the fixture's 2", sessions)
	}
}
