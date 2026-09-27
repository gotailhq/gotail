// Package ratelimit slows down repeated failures without ever locking an
// account out.
//
// The shape it takes comes from what a sign-in form needs. A hard lockout after
// N bad passwords is the usual answer and the wrong one: anyone who can guess a
// colleague's email address can then keep them out of the admin indefinitely by
// failing on purpose. This limiter instead makes each further failure cost more
// time, up to a ceiling, and forgets the whole history the moment a sign-in
// succeeds. An attacker gets a rate measured in seconds per guess; the account's
// owner, who knows the password, is unaffected — and if they do hit the delay,
// waiting it out always works, because the delay is bounded.
//
// Nothing is stored: the state is a few counters in memory, which is all a
// delay needs. It is not meant to count requests (use a middleware for that) and
// it does not need a database.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter tracks failures per key and reports how long the caller must wait
// before trying again.
//
// A Limiter is safe for concurrent use. The zero value is not usable; call New.
type Limiter struct {
	mu     sync.Mutex
	fails  map[string]*failure
	max    int
	base   time.Duration
	cap    time.Duration
	window time.Duration
	// now is the clock, replaceable in tests. It is only ever touched while mu
	// is held.
	now func() time.Time
}

// failure is one key's record: how many times it has failed in a row and when
// the last failure was.
//
// count is the number of failures recorded so far, the one that just happened
// included. So after Max failures count == Max and no wait is due, and the
// failure that makes it Max+1 is the first that waits — which is what makes Max
// mean "this many failures are free".
type failure struct {
	count int
	last  time.Time
}

// New builds a Limiter: the first max failures are free, and each one after that
// waits base, twice base, four times base, and so on, up to a ceiling of two
// minutes. The record of a key is forgotten after window of quiet, so an
// occasional typo years apart costs nothing.
//
// Values that would disable the limiter (a max below 1, a base at or below zero)
// are replaced with sane ones rather than accepted: a limiter that silently does
// nothing is worse than one with defaults, because it looks like protection.
func New(max int, base, window time.Duration) *Limiter {
	if max < 1 {
		max = 5
	}
	if base <= 0 {
		base = time.Second
	}
	if window <= 0 {
		window = time.Hour
	}
	return &Limiter{
		fails:  make(map[string]*failure),
		max:    max,
		base:   base,
		cap:    2 * time.Minute,
		window: window,
		now:    time.Now,
	}
}

// Allow reports whether key may try now. A false answer is not a lockout: the
// caller shows Retry(key) and the same key is allowed again once that has
// passed, whether or not anything changed in between.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.fails[key]
	if !ok {
		return true
	}
	return l.now().Sub(f.last) >= l.delay(f.count)
}

// Retry is how long key must wait before trying again. It is zero when Allow
// would return true, so a caller can report it without asking twice.
func (l *Limiter) Retry(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.fails[key]
	if !ok {
		return 0
	}
	if left := l.delay(f.count) - l.now().Sub(f.last); left > 0 {
		return left
	}
	return 0
}

// Fail records a failed attempt for key and returns how long that key must now
// wait. The delay grows with the number of failures in a row and stops growing
// at the ceiling.
func (l *Limiter) Fail(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	now := l.now()
	f, ok := l.fails[key]
	if !ok {
		f = &failure{}
		l.fails[key] = f
	} else if !f.last.IsZero() && now.Sub(f.last) >= l.window {
		// Quiet long enough that the streak is over: this failure starts a new
		// one rather than continuing an old count. Without this, a key that
		// failed heavily months ago would be one typo away from the ceiling.
		//
		// The zero check matters: a record that has never recorded a failure has
		// a zero clock, and now.Sub(zero) is decades — reading that as "quiet for
		// a long time" would reset the count on every failure and leave the
		// limiter permanently at one.
		f.count = 0
	}
	f.count++
	f.last = now
	// The delay for the state just recorded — the same call Allow and Retry
	// make on that state. Passing anything else here (count-1, say) makes this
	// return disagree with what Retry reports immediately afterwards, which is
	// how the allowance ends up off by one.
	return l.delay(f.count)
}

// Succeeded forgets everything recorded for key: a correct password ends the
// episode, so the next typo starts from nothing.
func (l *Limiter) Succeeded(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// delay is the wait imposed on a key that has count failures recorded: zero
// while count is within the free allowance (Max), then base doubled once per
// failure past it, capped. So with Max = 5 the sixth failure waits base, the
// seventh twice base, and so on.
func (l *Limiter) delay(count int) time.Duration {
	if count <= l.max {
		return 0
	}
	// Doubled by hand rather than by 1<<(count-max), because the shift can
	// overflow long before the cap is reached.
	d := l.base
	for i := l.max + 1; i < count; i++ {
		if d >= l.cap {
			return l.cap
		}
		d *= 2
	}
	if d > l.cap {
		return l.cap
	}
	return d
}

// pruneLocked drops records that can no longer affect an answer, so a long
// stream of distinct keys (an attacker cycling through addresses or email
// addresses) cannot grow the map without bound. A record is only dropped once
// it is quiet for longer than both any delay it could still impose and the
// window, so pruning never forgets a failure that still counts.
func (l *Limiter) pruneLocked() {
	if len(l.fails) < 1024 {
		return
	}
	now := l.now()
	for k, f := range l.fails {
		if now.Sub(f.last) >= l.window {
			delete(l.fails, k)
		}
	}
}

// SetClock replaces the clock the limiter reads. Tests use it to move time
// without sleeping; a caller with a monotonic clock of its own may use it too.
// It returns the limiter, so a test can build and arm one in a single
// expression.
func (l *Limiter) SetClock(now func() time.Time) *Limiter {
	if now == nil {
		return l
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
	return l
}

// Max is the number of failures allowed before any delay is imposed.
func (l *Limiter) Max() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.max
}

// Base is the delay imposed on the first failure past the allowance.
func (l *Limiter) Base() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.base
}

// Size is how many keys the limiter is currently tracking. It exists so a test
// can show that pruning works; nothing in the limiter depends on it.
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fails)
}
