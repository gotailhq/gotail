package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
)

// retryAfterOf asserts that a throttled response tells the client to wait, and
// returns the wait it named. The exact number is the limiter's own business
// (core/ratelimit tests it directly); what matters at this level is that a
// throttle is distinguishable from a wrong password, because the two call for
// different words on screen.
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

// TestRepeatedFailedSignInsAreThrottled is the core of the feature: failures are
// answered as failures while the allowance lasts, and the attempt after it is
// refused *before* its password is checked. That ordering is the point — a
// refusal costs no bcrypt, which is what makes guessing expensive rather than
// free.
func TestRepeatedFailedSignInsAreThrottled(t *testing.T) {
	env := newEnv(t)
	max := admin.LoginRateLimitMax

	// Max failures are answered as failures; the one after them starts the wait,
	// so the request that follows is the throttled one.
	for i := 1; i <= max; i++ {
		if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d of %d: %d, want 401", i, max, code)
		}
	}
	// This failure is the one that crosses the allowance, so it is still answered
	// as a failure — the throttle begins with the request after it.
	if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
		t.Fatalf("the failure that spends the allowance: %d, want 401", code)
	}

	// Every further request waits. `max` failures were free and the next one
	// started the delay, so this is the first request the throttle answers.
	if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusTooManyRequests {
		t.Fatalf("the request after the allowance: %d, want 429", code)
	}

	// Even the correct password waits. This is deliberate: if the throttle let a
	// correct password through, an attacker guessing passwords would be delayed
	// only on the guesses that were wrong, and the account's own password would
	// be the one attempt never slowed down.
	w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "editor@test.dev", "password": "pw-editor",
	})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("correct password while throttled: %d, want 429", w.Code)
	}
	retryAfterOf(t, out)
}

// TestThrottlingIsClearedByASuccessfulSignIn: a delay is not a lockout — which
// is the whole design. Someone who mistyped their way to a wait gets out of it
// by signing in correctly, so an attacker cannot keep a colleague out of the
// admin by failing on their account on purpose.
func TestThrottlingIsClearedByASuccessfulSignIn(t *testing.T) {
	env := newEnv(t)

	// One failure short of the allowance, so no wait is in force yet.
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

	// The history is gone, so the next failures start from nothing instead of
	// tipping straight past the allowance on the next typo.
	for i := 1; i <= admin.LoginRateLimitMax; i++ {
		if code := wrongPassword(t, env, "admin@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d after a success: %d, want 401 — the success did not clear the count", i, code)
		}
	}
}

// TestThrottlingFollowsTheAttemptedAccount: failing on one account must not stop
// anyone else from signing in. A limiter keyed only by client address would do
// exactly that, and would hand an attacker a way to lock out every user behind
// the same address by proxy.
func TestThrottlingFollowsTheAttemptedAccount(t *testing.T) {
	env := newEnv(t)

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

// TestSpreadingGuessesAcrossAccountsIsThrottled covers the second limit. An
// attacker who tries one password each on many accounts never trips any single
// account's allowance, so the account limit alone would let them guess forever;
// the per-address limit is what bounds that. It is set higher than the account
// limit because one address can be a whole office.
func TestSpreadingGuessesAcrossAccountsIsThrottled(t *testing.T) {
	env := newEnv(t)

	// A different account each time, so no account limit can be the cause; the
	// same client address throughout, so the address limit is.
	for i := 0; i < 200; i++ {
		code := wrongPassword(t, env, fmt.Sprintf("spray-%d@test.dev", i))
		if code != http.StatusTooManyRequests {
			continue
		}
		// The address is now paying a delay, so a real sign-in from it waits too
		// — which is what makes spraying pointless.
		w, out := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
			"email": "admin@test.dev", "password": "pw-admin",
		})
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("after the address limit, a real sign-in: %d, want 429", w.Code)
		}
		retryAfterOf(t, out)
		return
	}
	t.Fatal("guesses spread over many accounts were never throttled: the address limit is not applied")
}

// TestThrottledAttemptsAreAudited: a refusal is recorded with the throttle as
// its reason. The limiter's history is in memory and goes with the process, so
// the audit log is the only durable record that the attempt happened at all.
func TestThrottledAttemptsAreAudited(t *testing.T) {
	env := newEnv(t)

	// Spend the allowance, then make the two requests it takes for the throttle
	// to answer: the failure that starts the delay, then the throttled request
	// whose refusal is the row this test is looking for.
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

// TestThrottlingCanBeTurnedOff covers the switch. A project that enforces its own
// limits, or one deployed behind a proxy that makes every request look like the
// same address, turns this off and keeps plain failures.
func TestThrottlingCanBeTurnedOff(t *testing.T) {
	env := newEnv(t)
	env.server.SetLoginRateLimitEnabled(false)

	for i := 0; i < admin.LoginRateLimitMax*3; i++ {
		if code := wrongPassword(t, env, "editor@test.dev"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d with throttling off: %d, want 401", i+1, code)
		}
	}
}
