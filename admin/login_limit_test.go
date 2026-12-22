package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
)

// retryAfterOf returns the wait that a throttled response names.
func retryAfterOf(t *testing.T, out map[string]any) string {
	t.Helper()
	msg := fmt.Sprint(out["error"])
	const marker = "Try again in "
	i := strings.Index(msg, marker)
	if i < 0 {
		t.Fatalf("throttled response does not say how long to wait: %q", msg)
	}
	return msg[i+len(marker):]
}

// wrongPassword fails a sign-in on purpose and returns the status.
func wrongPassword(t *testing.T, env *testEnv, email string) int {
	t.Helper()
	w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": email, "password": "definitely-wrong",
	})
	return w.Code
}

func TestRepeatedFailedSignInsAreThrottled(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()
	max := admin.LoginRateLimitMax

	for i := 1; i <= max; i++ {
		if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d of %d: %d, want 401", i, max, code)
		}
	}
	// This failure starts the wait, so it is still answered as a failure.
	if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
		t.Fatalf("the failure that spends the allowance: %d, want 401", code)
	}

	if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusTooManyRequests {
		t.Fatalf("the request after the allowance: %d, want 429", code)
	}

	// The right password has to wait too, or the throttle would not slow down guessing.
	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "editor@test.dev", "password": "pw-editor",
	})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("correct password while throttled: %d, want 429", w.Code)
	}
	retryAfterOf(t, out)
}

func TestThrottlingIsClearedByASuccessfulSignIn(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()

	for i := 1; i < admin.LoginRateLimitMax; i++ {
		if code := wrongPassword(t, env, "admin@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d, want 401", i, code)
		}
	}

	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	}); w.Code != http.StatusOK {
		t.Fatalf("correct password within the allowance: %d, want 200", w.Code)
	}

	for i := 1; i <= admin.LoginRateLimitMax; i++ {
		if code := wrongPassword(t, env, "admin@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d after a success: %d, want 401 — the success did not clear the count", i, code)
		}
	}
}

// A limit per address would let an attacker lock out everyone behind the same one.
func TestThrottlingFollowsTheAttemptedAccount(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()

	for i := 1; i <= admin.LoginRateLimitMax+1; i++ {
		wrongPassword(t, env, "editor@test.dev")
	}
	if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusTooManyRequests {
		t.Fatalf("the failed account: %d, want 429", code)
	}

	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	}); w.Code != http.StatusOK {
		t.Fatalf("a different account from the same address: %d, want 200 — one account's failures leaked to another", w.Code)
	}
}

// One password tried on many accounts has to be limited in front of the application.
func TestSpreadingGuessesIsOutOfScope(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()

	for i := 0; i < admin.LoginRateLimitMax+3; i++ {
		if code := wrongPassword(t, env, fmt.Sprintf("spray-%d@test.dev", i)); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d on a fresh account: %d, want 401 — one account's failures leaked to another", i, code)
		}
	}
}

// The limiter is in memory, so the audit log is the only lasting record.
func TestThrottledAttemptsAreAudited(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()

	// One failure starts the wait, and one more attempt is refused.
	for i := 0; i < admin.LoginRateLimitMax+2; i++ {
		wrongPassword(t, env, "editor@test.dev")
	}

	rows, _ := auditRows(t, env, env.admin, "action="+audit.ActionLoginFailed)
	found := false
	for _, row := range rows {
		if strings.Contains(fmt.Sprint(row["details"]), "too many failed attempts") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no audit row gives the throttle as its reason; got %d rows", len(rows))
	}
}

func TestThrottlingCanBeTurnedOff(t *testing.T) {
	env := newEnv(t)
	env.server.SetLoginRateLimitEnabled(false)

	for i := 0; i < admin.LoginRateLimitMax*3; i++ {
		if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d with throttling off: %d, want 401", i+1, code)
		}
	}
}
