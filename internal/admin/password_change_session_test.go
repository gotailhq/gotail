package admin_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/rbac"
)

func accountID(t *testing.T, env *testEnv, email string) uint {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("loading %s: %v", email, err)
	}
	return u.Base().ID
}

func signIn(t *testing.T, env *testEnv, email, password string) string {
	t.Helper()
	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": email, "password": password,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("signing in as %s: %d %v", email, w.Code, out)
	}
	return sessionCookie(t, w)
}

func itoa(id uint) string { return strconv.FormatUint(uint64(id), 10) }

func TestTheSessionThatChangesThePasswordSurvivesIt(t *testing.T) {
	env := newEnv(t)

	id := accountID(t, env, "editor@test.dev")
	mine := signIn(t, env, "editor@test.dev", "pw-editor")
	stored, err := auth.NewUserStore(env.db).ByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), mine, map[string]string{
		"email": "editor@test.dev", "first_name": "Ed", "last_name": "Itor",
		"role": stored.Base().Role, "is_active": "1", "password": "the-password-i-just-chose",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("changing my own password: %d %v", w.Code, out)
	}

	if w, out := doJSON(t, env, "GET", "/admin/api/me", mine, nil); w.Code != http.StatusOK {
		t.Errorf("the session that changed the password was signed out: %d %v — "+
			"the new key has to be recorded for the session that made the change", w.Code, out)
	}
}

// A stolen cookie must stop working as soon as the password is changed.
func TestChangingAPasswordEndsOtherSessions(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")

	victim, attacker := signIn(t, env, "editor@test.dev", "pw-editor"), signIn(t, env, "editor@test.dev", "pw-editor")
	for _, tok := range []string{victim, attacker} {
		if w, _ := doJSON(t, env, "GET", "/admin/api/me", tok, nil); w.Code != http.StatusOK {
			t.Fatalf("session should work before the change: %d", w.Code)
		}
	}

	if w, out := doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), env.admin, map[string]string{
		"email": "editor@test.dev", "first_name": "Ed", "last_name": "Itor",
		"role": "editor", "is_active": "1", "password": "a-brand-new-password",
	}); w.Code != http.StatusOK {
		t.Fatalf("changing the password: %d %v", w.Code, out)
	}

	for name, tok := range map[string]string{"the other session": victim, "the stolen session": attacker} {
		w, _ := doJSON(t, env, "GET", "/admin/api/me", tok, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401 after the password changed", name, w.Code)
		}
	}

	if tok := signIn(t, env, "editor@test.dev", "a-brand-new-password"); tok == "" {
		t.Error("the new password does not sign in")
	}
	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "editor@test.dev", "password": "pw-editor",
	})
	if w.Code != http.StatusUnauthorized {
		t.Errorf("the old password still signs in: %d", w.Code)
	}
}

func TestChangingSomeoneElsesPasswordEndsTheirSessions(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	editorSession := signIn(t, env, "editor@test.dev", "pw-editor")

	if w, _ := doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), env.admin, map[string]string{
		"email": "editor@test.dev", "first_name": "Ed", "last_name": "Itor",
		"role": "editor", "is_active": "1", "password": "set-by-the-manager",
	}); w.Code != http.StatusOK {
		t.Fatalf("resetting the password: %d", w.Code)
	}

	if w, _ := doJSON(t, env, "GET", "/admin/api/me", editorSession, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("the reset account kept its session: %d", w.Code)
	}
}

// Sessions are tied to the password hash, not to something that every save changes.
func TestSavingAnAccountWithoutChangingThePasswordKeepsSessions(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	editorSession := signIn(t, env, "editor@test.dev", "pw-editor")

	if w, _ := doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), env.admin, map[string]string{
		"email": "editor@test.dev", "first_name": "Renamed", "last_name": "Person",
		"role": "editor", "is_active": "1",
	}); w.Code != http.StatusOK {
		t.Fatalf("editing the profile: %d", w.Code)
	}

	if w, _ := doJSON(t, env, "GET", "/admin/api/me", editorSession, nil); w.Code != http.StatusOK {
		t.Errorf("a profile edit signed the account out: %d", w.Code)
	}
}

// A leaked sessions table must hold nothing that can be used to sign in.
func TestTheSessionRowDoesNotHoldThePasswordHash(t *testing.T) {
	env := newEnv(t)
	tok := signIn(t, env, "editor@test.dev", "pw-editor")

	var row struct{ AuthKey string }
	if err := env.db.Raw("SELECT auth_key FROM gotail_sessions WHERE user_id = ?", accountID(t, env, "editor@test.dev")).
		Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.AuthKey == "" {
		t.Fatal("the session recorded no key, so it is not bound to the password")
	}
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), "editor@test.dev")
	if err != nil {
		t.Fatal(err)
	}
	if row.AuthKey == u.Base().PasswordHash {
		t.Error("the session stores the password hash itself")
	}
	// The token is not stored either, only its hash.
	var byToken int64
	_ = env.db.Raw("SELECT COUNT(*) FROM gotail_sessions WHERE token_hash = ?", tok).Scan(&byToken).Error
	if byToken != 0 {
		t.Error("the session token is stored in the clear")
	}
}

func TestSigningInAgainAfterAPasswordChangeIsAudited(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), env.admin, map[string]string{
		"email": "editor@test.dev", "first_name": "Ed", "last_name": "Itor",
		"role": "editor", "is_active": "1", "password": "another-new-password",
	})
	signIn(t, env, "editor@test.dev", "another-new-password")

	rows, _ := auditRows(t, env, env.admin, "action="+audit.ActionLogin)
	if len(rows) == 0 {
		t.Error("no sign-in was recorded after the password change")
	}
}

// Another tab asks for something while a signal still runs, such as one that sends an e-mail.
func TestTheSessionSurvivesASlowSignal(t *testing.T) {
	env := newEnv(t)
	mine := addAccount(t, env, "tabs@test.dev", rbac.RoleEditor)
	var meanwhile int
	hooks.AfterSave(func(_ context.Context, u *auth.User) error {
		if u.Email == "tabs@test.dev" {
			w, _ := doJSON(t, env, "GET", "/admin/api/me", mine, nil)
			meanwhile = w.Code
		}
		return nil
	})
	path := "/admin/api/users/" + itoa(accountID(t, env, "tabs@test.dev"))
	if w, out := doJSON(t, env, "PUT", path, mine, map[string]string{"password": "the-password-i-just-chose"}); w.Code != http.StatusOK {
		t.Fatalf("changing my own password: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", mine, nil); meanwhile != http.StatusOK || w.Code != http.StatusOK {
		t.Errorf("the session answers %d while the signal runs, and %d afterwards", meanwhile, w.Code)
	}
}
