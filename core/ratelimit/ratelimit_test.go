package ratelimit_test

import (
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/ratelimit"
)

// fakeClock stands still until advance moves it.
type fakeClock struct{ t time.Time }

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestFailuresWithinTheAllowanceAreFree(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(3, time.Second, time.Hour).SetClock(clock.now)

	for i := 1; i <= 3; i++ {
		if d := l.Fail("a@b.test"); d != 0 {
			t.Fatalf("failure %d waited %v, want no delay", i, d)
		}
		if !l.Allow("a@b.test") {
			t.Fatalf("failure %d left the key disallowed", i)
		}
	}
}

func TestDelayGrowsWithEachFailurePastTheAllowance(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(2, time.Second, time.Hour).SetClock(clock.now)

	l.Fail("a@b.test") // 1: within the allowance, free
	l.Fail("a@b.test") // 2: within the allowance, free
	if d := l.Fail("a@b.test"); d != time.Second {
		t.Fatalf("first failure past the allowance = %v, want 1s", d)
	}
	if d := l.Fail("a@b.test"); d != 2*time.Second {
		t.Fatalf("second failure past the allowance = %v, want 2s", d)
	}
	if d := l.Fail("a@b.test"); d != 4*time.Second {
		t.Fatalf("third failure past the allowance = %v, want 4s", d)
	}
}

func TestDelayIsCappedSoTheAccountIsNeverPermanentlyLocked(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, time.Second, time.Hour).SetClock(clock.now)

	var d time.Duration
	for i := 0; i < 200; i++ {
		d = l.Fail("a@b.test")
	}
	if d != 2*time.Minute {
		t.Fatalf("delay after 200 failures = %v, want the 2m ceiling", d)
	}

	if l.Allow("a@b.test") {
		t.Fatal("key allowed during the backoff")
	}
	clock.advance(2 * time.Minute)
	if !l.Allow("a@b.test") {
		t.Fatal("key still refused after the ceiling elapsed: this is a lockout")
	}
}

func TestAllowIsFalseDuringTheDelayAndTrueAfterIt(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, 8*time.Second, time.Hour).SetClock(clock.now)

	l.Fail("a@b.test")
	l.Fail("a@b.test") // now waiting 8s

	if l.Allow("a@b.test") {
		t.Fatal("allowed while waiting")
	}
	if got := l.Retry("a@b.test"); got != 8*time.Second {
		t.Fatalf("Retry = %v, want 8s", got)
	}

	clock.advance(3 * time.Second)
	if l.Allow("a@b.test") {
		t.Fatal("allowed after only 3 of 8 seconds")
	}
	if got := l.Retry("a@b.test"); got != 5*time.Second {
		t.Fatalf("Retry after 3s = %v, want 5s", got)
	}

	clock.advance(5 * time.Second)
	if !l.Allow("a@b.test") {
		t.Fatal("still refused after the full delay")
	}
	if got := l.Retry("a@b.test"); got != 0 {
		t.Fatalf("Retry once allowed = %v, want 0", got)
	}
}

func TestSuccessForgetsTheHistory(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, time.Second, time.Hour).SetClock(clock.now)

	l.Fail("a@b.test") // within the allowance
	l.Fail("a@b.test") // past it: now waiting
	if l.Allow("a@b.test") {
		t.Fatal("key should be waiting")
	}

	l.Succeeded("a@b.test")
	if !l.Allow("a@b.test") {
		t.Fatal("a correct password must clear the wait immediately")
	}
	if d := l.Fail("a@b.test"); d != 0 {
		t.Fatalf("next failure after success = %v, want no delay", d)
	}
}

func TestKeysAreIndependent(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, time.Minute, time.Hour).SetClock(clock.now)

	l.Fail("a@b.test")
	l.Fail("a@b.test")

	if l.Allow("a@b.test") {
		t.Fatal("the failing key should be waiting")
	}
	if !l.Allow("c@d.test") {
		t.Fatal("one account's failures must not affect another")
	}
}

func TestQuietKeysAreForgotten(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, time.Second, 10*time.Minute).SetClock(clock.now)

	l.Fail("a@b.test")
	l.Fail("a@b.test")
	clock.advance(11 * time.Minute)

	if !l.Allow("a@b.test") {
		t.Fatal("an old failure should not still be counted")
	}
	if d := l.Fail("a@b.test"); d != 0 {
		t.Fatalf("failure after the quiet window = %v, want no delay", d)
	}
}

func TestPruneKeepsTheMapBounded(t *testing.T) {
	clock := newClock()
	l := ratelimit.New(1, time.Second, time.Minute).SetClock(clock.now)

	for i := 0; i < 5000; i++ {
		l.Fail(string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + "@x.test")
		clock.advance(time.Millisecond)
	}
	size := l.Size()
	if size > 1024 {
		t.Fatalf("limiter holds %d keys, want the pruning threshold or below", size)
	}
	if size == 0 {
		t.Fatal("limiter pruned every key, including recent ones")
	}
}

func TestNewReplacesValuesThatWouldDisableTheLimiter(t *testing.T) {
	l := ratelimit.New(0, 0, 0).SetClock(newClock().now)
	if l.Max() < 1 {
		t.Fatalf("Max = %d, want a usable default", l.Max())
	}
	if l.Base() <= 0 {
		t.Fatalf("Base = %v, want a usable default", l.Base())
	}
}
