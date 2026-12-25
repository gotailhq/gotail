// Package cache stores derived values and the counters that invalidate them.
//
// A value's key carries the counters of the scopes it was derived from, so
// bumping a scope makes every entry keyed with it unreachable.
package cache

import (
	"context"
	"strconv"
	"time"
)

// Scopes of cached values. GoTail bumps only ScopeSites and ScopePolicy.
const (
	ScopeSites  = "sites"
	ScopePolicy = "policy"
)

// Cache stores values under keys with an expiry, and counters under keys. An
// implementation must be safe for concurrent use.
type Cache interface {
	// Get returns the value at key. A missing or expired key is ok=false; an error
	// means the cache could not be read. The returned slice is read-only.
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Set stores value at key for ttl. A ttl of zero means no expiry.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Incr adds one to the counter at key, creating it at 1, and returns the new
	// value. It is atomic, and a counter is readable through Get.
	Incr(ctx context.Context, key string) (int64, error)
}

// Generations reads and bumps the counters of scopes.
type Generations struct {
	c Cache
}

// NewGenerations builds the generation reader over c. A nil cache leaves every
// stamp at zero.
func NewGenerations(c Cache) *Generations { return &Generations{c: c} }

// Stamp returns the counter of a scope, for use in a cache key. If it cannot be read, the
// stamp is another one every second: nothing old is reused, and the database survives it.
func (g *Generations) Stamp(ctx context.Context, scope string) string {
	if g == nil || g.c == nil {
		return "0"
	}
	count, ok, err := g.c.Get(ctx, counterKey(scope))
	switch {
	case err != nil:
		return "!" + strconv.FormatInt(time.Now().Unix(), 10)
	case !ok:
		return "0"
	}
	return string(count)
}

// Bump moves a scope's counter on.
func (g *Generations) Bump(ctx context.Context, scope string) error {
	if g == nil || g.c == nil {
		return nil
	}
	_, err := g.c.Incr(ctx, counterKey(scope))
	return err
}

func counterKey(scope string) string { return "gen:" + scope }
