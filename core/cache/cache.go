// Package cache stores derived values and the counters that invalidate them.
//
// A value's key carries the counters of the scopes it was derived from, so
// bumping a scope makes every entry keyed with it unreachable.
package cache

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Scopes name the rows a cached value can be derived from.
const (
	ScopePages    = "pages"
	ScopeSites    = "sites"
	ScopeSnippets = "snippets"
	ScopeSettings = "settings"
	ScopePolicy   = "policy"
)

// Cache stores values under keys with an expiry, and counters under keys. An
// implementation must be safe for concurrent use.
type Cache interface {
	// Get returns the value at key. A missing or expired key is ok=false with no
	// error; an error means the cache could not be read. Either way the caller
	// rebuilds. The returned slice is read-only.
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Set stores value at key for ttl. A ttl of zero means no expiry.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Delete removes key. Deleting a key that is not there is not an error.
	Delete(ctx context.Context, key string) error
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

// Stamp returns the counters of scopes as a dotted string, for the key of a
// value derived from them. A scope nothing has bumped reads as zero.
//
// A counter that cannot be read gives a stamp no cached entry can match, so the
// caller rebuilds rather than reusing a value that may be stale.
func (g *Generations) Stamp(ctx context.Context, scopes ...string) string {
	if g == nil || g.c == nil {
		return "0"
	}
	var out strings.Builder
	for _, scope := range scopes {
		out.WriteByte('.')
		n, ok := g.current(ctx, scope)
		if !ok {
			return "!" + strconv.FormatInt(time.Now().UnixNano(), 10)
		}
		out.WriteString(strconv.FormatInt(n, 10))
	}
	return strings.TrimPrefix(out.String(), ".")
}

// Bump moves a scope's counter on.
func (g *Generations) Bump(ctx context.Context, scope string) error {
	if g == nil || g.c == nil {
		return nil
	}
	_, err := g.c.Incr(ctx, counterKey(scope))
	return err
}

// current reads a scope's counter, and reports whether it could be read.
func (g *Generations) current(ctx context.Context, scope string) (int64, bool) {
	raw, ok, err := g.c.Get(ctx, counterKey(scope))
	if err != nil {
		return 0, false
	}
	if !ok {
		return 0, true
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return 0, true
	}
	return n, true
}

// counterKey is the cache key holding a scope's counter.
func counterKey(scope string) string { return "gen:" + scope }
