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
	l.byAddress.SetClock(func() time.Time { return clock })

	// The first three are free; the fourth records the failure that starts the
	// wait, which is what the next arriving request is measured against.
	for i := 1; i <= 3; i++ {
		if d := l.failed("a@b.test", "10.0.0.1"); d != 0 {
			t.Fatalf("failure %d returned %v, want no wait", i, d)
		}
	}
	if _, blocked := l.blocked("a@b.test", "10.0.0.1"); blocked {
		t.Fatal("throttled while still within the allowance")
	}
	l.failed("a@b.test", "10.0.0.1")

	wait, blocked := l.blocked("a@b.test", "10.0.0.1")
	if !blocked {
		t.Fatalf("the attempt after the allowance was not blocked")
	}
	if wait <= 0 {
		t.Fatalf("blocked but the wait is %v", wait)
	}
}

// TestLoginLimiterForgetsOnSuccess: a correct password clears both keys.
func TestLoginLimiterForgetsOnSuccess(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(2)
	l.byAccount.SetClock(func() time.Time { return clock })
	l.byAddress.SetClock(func() time.Time { return clock })

	for i := 0; i < 3; i++ {
		l.failed("a@b.test", "10.0.0.1")
	}
	if _, blocked := l.blocked("a@b.test", "10.0.0.1"); !blocked {
		t.Fatal("expected a wait before the success")
	}

	l.succeeded("a@b.test", "10.0.0.1")
	if _, blocked := l.blocked("a@b.test", "10.0.0.1"); blocked {
		t.Fatal("a success did not clear the wait")
	}
}

// TestLoginLimiterIsPerAccountAndPerAddress documents which key each limit uses:
// the account limit follows the email, the address limit follows the client, and
// neither is fooled by the other changing.
func TestLoginLimiterIsPerAccountAndPerAddress(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(2)
	l.byAccount.SetClock(func() time.Time { return clock })
	l.byAddress.SetClock(func() time.Time { return clock })

	// Three failures on one account, from one address: the account limit trips.
	for i := 0; i < 3; i++ {
		l.failed("a@b.test", "10.0.0.1")
	}
	if _, blocked := l.blocked("a@b.test", "10.0.0.1"); !blocked {
		t.Fatal("the account that failed is not blocked")
	}
	// A different account from the same address is unaffected, because the
	// address limit (20) has not been reached.
	if _, blocked := l.blocked("c@d.test", "10.0.0.1"); blocked {
		t.Fatal("an unrelated account was blocked by another account's failures")
	}
	// The same account from another address is still blocked: the account limit
	// is not tied to where the attempt came from.
	if _, blocked := l.blocked("a@b.test", "10.0.0.99"); !blocked {
		t.Fatal("the account limit did not follow the account")
	}
}

// TestLoginLimiterAddressLimitIsSeparate checks the second limit exists and is
// looser than the account one, so one office address is not throttled at the
// rate a single account is.
func TestLoginLimiterAddressLimitIsSeparate(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newLoginLimiter(2)
	l.byAccount.SetClock(func() time.Time { return clock })
	l.byAddress.SetClock(func() time.Time { return clock })

	// The first loginAddressFailures are free, so the failure that starts the
	// address's wait is the one after them.
	for i := 0; i < loginAddressFailures; i++ {
		// A fresh account each time, so only the address accumulates.
		l.failed(string(rune('a'+i%26))+"@x.test", "10.0.0.1")
	}
	l.failed("last@x.test", "10.0.0.1")

	// It must now wait for an account that has never failed, which is the point
	// of having this second limit at all.
	if _, blocked := l.blocked("someone-new@x.test", "10.0.0.1"); !blocked {
		t.Fatalf("after %d failures a fresh account from that address was not blocked", loginAddressFailures+1)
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
