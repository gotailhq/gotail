// Package away leaves the cache of a project alone for a moment when it does not answer, such as a Redis whose computer is
// gone. Otherwise every step of a visit would wait for it.
package away

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"gotail.org/core/cache"
)

const (
	slow  = 500 * time.Millisecond
	pause = 5 * time.Second
)

var errAway = errors.New("the cache does not answer, and is asked again in a moment")

type watched struct {
	cache.Cache              // Incr always asks: other servers have to hear of a change
	until       atomic.Int64 // in nanoseconds, or 0. Nobody asks before, and then one does.
}

// Watch returns c with an error at once for as long as it is away.
func Watch(c cache.Cache) cache.Cache { return &watched{Cache: c} }

func (w *watched) Get(ctx context.Context, key string) (value []byte, ok bool, err error) {
	err = w.ask(func() error {
		value, ok, err = w.Cache.Get(ctx, key)
		return err
	})
	return value, ok, err
}

func (w *watched) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return w.ask(func() error { return w.Cache.Set(ctx, key, value, ttl) })
}

func (w *watched) ask(do func() error) error {
	began, until := time.Now(), w.until.Load()
	if until > 0 && (began.UnixNano() < until || !w.until.CompareAndSwap(until, began.Add(pause).UnixNano())) {
		return errAway
	}
	err := do()
	if err != nil && time.Since(began) > slow { // one that is only slow has the right answer, and nothing would be kept meanwhile
		w.until.Store(time.Now().Add(pause).UnixNano())
	} else if until > 0 {
		w.until.Store(0)
	}
	return err
}
