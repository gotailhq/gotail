package admin

import (
	"testing"
	"time"
)

func TestLoginLimiterBlocksAfterTheAllowance(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(3)
	l.byAccount.SetClock(func() time.Time { return clock })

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

// No limit per address, on purpose: addresses can be forged, and an office shares one.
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
	if _, blocked := l.blocked("c@d.test"); blocked {
		t.Fatal("an unrelated account was blocked by another account's failures")
	}
	// One password tried on many accounts is not limited here, by design.
	for i := 0; i < 100; i++ {
		l.failed(string(rune('a'+i%26)) + "@spray.test")
	}
	if _, blocked := l.blocked("fresh@spray.test"); blocked {
		t.Fatal("spraying was blocked, which the account-only limiter does not do")
	}
}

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
