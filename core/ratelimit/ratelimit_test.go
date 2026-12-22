package ratelimit_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/ratelimit"
)

const key = "a@b.test"

// newLimiter returns a limiter on a clock that only advance moves.
func newLimiter(max int, base, window time.Duration) (l *ratelimit.Limiter, advance func(time.Duration)) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l = ratelimit.New(max, base, window).SetClock(func() time.Time { return now })
	return l, func(d time.Duration) { now = now.Add(d) }
}

func TestTheWaitGrowsWithEachFailurePastTheAllowance(t *testing.T) {
	l, advance := newLimiter(2, time.Second, time.Hour)
	for i := 1; i <= 3; i++ {
		if d := l.Attempt(key); d != 0 {
			t.Fatalf("attempt %d waits %v, want none", i, d)
		}
	}
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if d := l.Attempt(key); d != want {
			t.Fatalf("wait = %v, want %v", d, want)
		}
		advance(want - time.Millisecond)
		if d := l.Attempt(key); d != time.Millisecond {
			t.Fatalf("just before the end of %v: %v left, want 1ms", want, d)
		}
		advance(time.Millisecond)
		if d := l.Attempt(key); d != 0 {
			t.Fatalf("after %v: still waits %v", want, d)
		}
	}
}

func TestTheWaitIsNeverALockout(t *testing.T) {
	l, advance := newLimiter(1, time.Second, 24*time.Hour)
	for range 200 {
		advance(l.Attempt(key))
	}
	l.Attempt(key)
	if d := l.Attempt(key); d != 2*time.Minute {
		t.Errorf("wait after many failures = %v, want the 2m ceiling", d)
	}
}

func TestSuccessForgetsTheFailures(t *testing.T) {
	l, _ := newLimiter(1, time.Second, time.Hour)
	l.Attempt(key)
	l.Attempt(key)
	if l.Attempt(key) == 0 {
		t.Fatal("the key should be waiting")
	}
	l.Succeeded(key)
	for i := 1; i <= 2; i++ {
		if d := l.Attempt(key); d != 0 {
			t.Fatalf("attempt %d after a success waits %v", i, d)
		}
	}
}

func TestKeysAreIndependent(t *testing.T) {
	l, _ := newLimiter(1, time.Minute, time.Hour)
	for range 3 {
		l.Attempt(key)
	}
	if d := l.Attempt("c@d.test"); d != 0 {
		t.Errorf("another key's failures cost this one %v", d)
	}
}

func TestQuietKeysAreForgotten(t *testing.T) {
	l, advance := newLimiter(1, time.Second, 10*time.Minute)
	l.Attempt(key)
	l.Attempt(key)
	advance(11 * time.Minute)
	for i := 1; i <= 2; i++ {
		if d := l.Attempt(key); d != 0 {
			t.Fatalf("attempt %d after the quiet window waits %v", i, d)
		}
	}
}

func TestAttemptsMadeAtOnceAllCount(t *testing.T) {
	l, _ := newLimiter(3, time.Second, time.Hour)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if l.Attempt(key) == 0 {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 4 {
		t.Errorf("%d attempts went on, want the 3 free ones and the one that starts the wait", n)
	}
}

func TestPruneKeepsTheMapBounded(t *testing.T) {
	l, advance := newLimiter(1, time.Second, time.Minute)
	for i := range 5000 {
		l.Attempt(time.Duration(i).String())
		advance(100 * time.Millisecond)
	}
	if size := l.Size(); size == 0 || size > 1024 {
		t.Errorf("limiter holds %d keys, want between 1 and 1024", size)
	}
}

func TestNewReplacesValuesThatWouldDisableTheLimiter(t *testing.T) {
	l, _ := newLimiter(0, 0, 0)
	for range 100 {
		l.Attempt(key)
	}
	if l.Attempt(key) == 0 {
		t.Error("nothing waits after 100 failures")
	}
}
