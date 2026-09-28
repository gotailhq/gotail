package admin

import (
	"testing"
	"time"
)

// TestLoginLimiterBlocksAfterTheAllowance pins the limiter's own boundary,
// separately from the HTTP layer: with max = 3, the first three failures are
// answered as failures and the fourth is the one that starts the wait. This is
// the off-by-one that a test through the handler makes hard to see, so it is
// measured here directly.
func TestLoginLimiterBlocksAfterTheAllowance(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(3)
	l.byAccount.SetClock(func() time.Time { return clock })

	// The first three are free; the fourth records the failure that starts the
	// wait, which is what the next arriving request is measured against.
	for i := 1; i <= 3; i++ {
		if d := l.failed("a@b.test"); d != 0 {
			t.Fatalf("failure %d returned %v, want no wait", i, d)
		}
	}
	if _, blocked := l.blocked("a@b.test"); blocked {
		t.Fatal("throttled while still within the allowance")
	}
	l.failed("a@b.test")

	wait, blocked := l.blocked("a@b.test")
	if !blocked {
		t.Fatalf("the attempt after the allowance was not blocked")
	}
	if wait <= 0 {
		t.Fatalf("blocked but the wait is %v", wait)
	}
}

// TestLoginLimiterForgetsOnSuccess: a correct password clears the history.
func TestLoginLimiterForgetsOnSuccess(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(2)
	l.byAccount.SetClock(func() time.Time { return clock })

	for i := 0; i < 3; i++ {
		l.failed("a@b.test")
	}
	if _, blocked := l.blocked("a@b.test"); !blocked {
		t.Fatal("expected a wait before the success")
	}

	l.succeeded("a@b.test")
	if _, blocked := l.blocked("a@b.test"); blocked {
		t.Fatal("a success did not clear the wait")
	}
}

// TestLoginLimiterFollowsTheAccount: the limit follows the account being tried,
// so one account's failures never block another.
//
// Nothing here keys on where the attempt came from. The per-address limit that
// used to sit behind this one was dropped: the address had to come from the
// request, so a caller chose their own bucket, and an address is not a person —
// an office shares one. Bounding a single attacker who spreads guesses over many
// accounts is a job for whatever sits in front of the application, where the
// client's address is known rather than claimed.
func TestLoginLimiterFollowsTheAccount(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(2)
	l.byAccount.SetClock(func() time.Time { return clock })

	for i := 0; i < 3; i++ {
		l.failed("a@b.test")
	}
	if _, blocked := l.blocked("a@b.test"); !blocked {
		t.Fatal("the account that failed is not blocked")
	}
	// An unrelated account is untouched by another account's failures, however
	// many addresses they came from.
	if _, blocked := l.blocked("c@d.test"); blocked {
		t.Fatal("an unrelated account was blocked by another account's failures")
	}
	// Spreading one password over many accounts is not bounded here at all, by
	// design: each account sees a first failure, which is free.
	for i := 0; i < 100; i++ {
		l.failed(string(rune('a'+i%26)) + "@spray.test")
	}
	if _, blocked := l.blocked("fresh@spray.test"); blocked {
		t.Fatal("spraying was blocked, which the account-only limiter does not do")
	}
}

// TestLoginLimiterKeysHoldNoEmailAddresses: the limiter is in-memory state on a
// request path, so it stores a hash rather than the address itself.
func TestLoginLimiterKeysHoldNoEmailAddresses(t *testing.T) {
	key := accountKey("Someone@Example.test")
	if key == "" {
		t.Fatal("accountKey returned nothing")
	}
	if contains(key, "someone") || contains(key, "@") || contains(key, "example") {
		t.Fatalf("accountKey(%q) = %q, which still carries the address", "Someone@Example.test", key)
	}
	// Case and surrounding space must not make two keys out of one account.
	if accountKey(" Someone@Example.test ") != key {
		t.Error("accountKey is not case- and space-insensitive")
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
