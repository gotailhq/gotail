package admin_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
)

// accountID returns the id of the account with this email.
func accountID(t *testing.T, env *testEnv, email string) uint {
	t.Helper()
	u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("loading %s: %v", email, err)
	}
	return u.Base().ID
}

// signIn signs in and returns the session cookie, failing the test if the
// credentials are refused.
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

// itoa formats an account id for a URL.
func itoa(id uint) string { return strconv.FormatUint(uint64(id), 10) }

// TestTheSessionThatChangesThePasswordSurvivesIt is the other half of the rule, and
// the reason Django needs update_session_auth_hash(): the person who just set a new
// password must not be thrown out of the screen they set it on. Their own session
// was not the one being revoked.
func TestTheSessionThatChangesThePasswordSurvivesIt(t *testing.T) {
	env := newEnv(t)

	// The account changes its own password, using its own session to do it. The
	// payload is what the account screen submits: the profile fields, the access
	// fields as they already are, and the new password. The editor role holds
	// user:manage, so this takes the same path as any other account edit — which is
	// the path that saves a password.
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

	// The very next request with that same session must still work.
	if w, out := doJSON(t, env, "GET", "/admin/api/me", mine, nil); w.Code != http.StatusOK {
		t.Errorf("the session that changed the password was signed out: %d %v — "+
			"the new key has to be recorded for the session that made the change", w.Code, out)
	}
}

// TestChangingAPasswordEndsOtherSessions is the point of the binding: an attacker
// holding a stolen cookie loses it the moment the password is changed, which is
// what someone changing their password is trying to achieve.
func TestChangingAPasswordEndsOtherSessions(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")

	// Two sessions for the same account: the victim's, and one an attacker holds.
	victim, attacker := signIn(t, env, "editor@test.dev", "pw-editor"), signIn(t, env, "editor@test.dev", "pw-editor")
	for _, tok := range []string{victim, attacker} {
		if w, _ := doJSON(t, env, "GET", "/admin/api/me", tok, nil); w.Code != http.StatusOK {
			t.Fatalf("session should work before the change: %d", w.Code)
		}
	}

	// The password changes, through the account screen.
	if w, out := doJSON(t, env, "PUT", "/admin/api/users/"+itoa(id), env.admin, map[string]string{
		"email": "editor@test.dev", "first_name": "Ed", "last_name": "Itor",
		"role": "editor", "is_active": "1", "password": "a-brand-new-password",
	}); w.Code != http.StatusOK {
		t.Fatalf("changing the password: %d %v", w.Code, out)
	}

	// Both older sessions are refused, and refused immediately rather than at
	// their expiry.
	for name, tok := range map[string]string{"the other session": victim, "the stolen session": attacker} {
		w, _ := doJSON(t, env, "GET", "/admin/api/me", tok, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401 after the password changed", name, w.Code)
		}
	}

	// Signing in with the new password works, so the account is not locked out.
	if tok := signIn(t, env, "editor@test.dev", "a-brand-new-password"); tok == "" {
		t.Error("the new password does not sign in")
	}
	// And the old one does not.
	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "editor@test.dev", "password": "pw-editor",
	})
	if w.Code != http.StatusUnauthorized {
		t.Errorf("the old password still signs in: %d", w.Code)
	}
}

// TestChangingSomeoneElsesPasswordEndsTheirSessions: an account manager resetting
// a colleague's password has the same effect, which is the case that matters when
// the colleague's session is the thing being revoked.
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

// TestSavingAnAccountWithoutChangingThePasswordKeepsSessions is the other half:
// an edit that does not touch the password must not sign anyone out. A binding
// keyed on something that changes on every save — the row's UpdateAt, say — would
// break this, which is why it is keyed on the password hash itself.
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

// TestTheSessionRowDoesNotHoldThePasswordHash: what a session records is a keyed
// hash, not the stored password hash, so a leaked sessions table is not a copy of
// anything that can be presented elsewhere.
func TestTheSessionRowDoesNotHoldThePasswordHash(t *testing.T) {
	env := newEnv(t)
	tok := signIn(t, env, "editor@test.dev", "pw-editor")

	var row struct{ AuthKey string }
	if err := env.db.Raw("SELECT auth_key FROM sessions WHERE user_id = ?", accountID(t, env, "editor@test.dev")).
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
	// The token is not stored either, only its hash (see the session store).
	var byToken int64
	_ = env.db.Raw("SELECT COUNT(*) FROM sessions WHERE token_hash = ?", tok).Scan(&byToken).Error
	if byToken != 0 {
		t.Error("the session token is stored in the clear")
	}
}

// TestSigningInAgainAfterAPasswordChangeIsAudited is a light check that the flow
// does not quietly break the audit trail: the sign-in after the change is logged
// like any other.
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
