package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
)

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
