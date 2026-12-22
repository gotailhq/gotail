// Package ratelimit makes each repeated failure wait longer, up to a ceiling. It delays
// rather than locks out: a lockout would let anyone who knows an email address block that
// account for good. Everything is kept in memory.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter tracks failures per key. It is safe for concurrent use; create one with New.
type Limiter struct {
	mu     sync.Mutex
	fails  map[string]*failure
	max    int
	base   time.Duration
	cap    time.Duration
	window time.Duration
	// now is the clock. Tests replace it.
	now func() time.Time
}

// failure is one key's record. count includes the latest failure, so max failures are
// free and the next one waits.
type failure struct {
	count int
	last  time.Time
}

// New builds a Limiter: the first max failures are free, and each one after that waits
// base, twice base, four times base, up to two minutes. A key is forgotten after window
// of quiet. Values that would disable the limiter are replaced with defaults.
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

// Attempt returns how long key must wait. Zero means it may go on: the attempt then counts
// as a failure until Succeeded is called, so that attempts made at once all count.
func (l *Limiter) Attempt(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	now := l.now()
	f, ok := l.fails[key]
	if !ok {
		f = &failure{}
		l.fails[key] = f
	}
	quiet := now.Sub(f.last)
	if left := l.delay(f.count) - quiet; left > 0 {
		return left
	}
	if quiet >= l.window {
		f.count = 0
	}
	f.count++
	f.last = now
	return 0
}

// Succeeded forgets everything recorded for key.
func (l *Limiter) Succeeded(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// delay is the wait after count failures: zero up to max, then base, doubled with every
// further failure up to the ceiling.
func (l *Limiter) delay(count int) time.Duration {
	if count <= l.max {
		return 0
	}
	// A shift by count-max could overflow.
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

// pruneLocked drops the records older than window once there are many, so that a stream
// of new keys does not fill the memory. The caller must hold mu.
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

// SetClock replaces the clock, for tests, and returns the limiter.
func (l *Limiter) SetClock(now func() time.Time) *Limiter {
	if now == nil {
		return l
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
	return l
}

// Size is how many keys the limiter is tracking.
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fails)
}
