// Package inside looks after pages and entries that show others in their blocks, which may show the first ones again.
package inside

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"

	"gotail.org/internal/logs"
)

const (
	levels = 5      // of pages and entries with their blocks. When each shows five others, these are 781.
	most   = 10_000 // blocks on the levels below the first one
)

// thing is a page, or an entry of a table.
type thing struct {
	table string
	id    uint
}

func (t thing) String() string { return fmt.Sprint(t.table, " ", t.id) }

// place is where something is shown.
type place struct {
	chain []thing // from the page that somebody has opened to what is shown here
	why   string  // it is shown without its blocks, if there is a reason
	whole *whole
}

// whole is a page with everything that is inside of it.
type whole struct {
	blocks              atomic.Int32 // see most
	saidWhy, saidEnough atomic.Bool
}

type key struct{}

// Page is ctx for the blocks of a page.
func Page(ctx context.Context, id uint) context.Context { return Entry(ctx, "page", id) }

// Entry is ctx for the blocks of an entry.
func Entry(ctx context.Context, table string, id uint) context.Context {
	t := thing{table, id}
	outer, _ := ctx.Value(key{}).(place)
	at := place{chain: append(slices.Clone(outer.chain), t), why: outer.why, whole: outer.whole}
	if at.whole == nil {
		at.whole = new(whole)
	}
	switch {
	case at.why != "":
	case slices.Contains(outer.chain, t):
		at.why = t.String() + " would be shown inside itself"
	case len(outer.chain) > levels:
		at.why = t.String() + " is too deep inside of others"
	}
	return context.WithValue(ctx, key{}, at)
}

// LeavePage is ctx for what a page leads to, which may be the page again.
func LeavePage(ctx context.Context, id uint) context.Context {
	at, _ := ctx.Value(key{}).(place)
	if last := len(at.chain) - 1; last >= 0 && at.chain[last] == (thing{"page", id}) {
		at.chain = at.chain[:last]
		return context.WithValue(ctx, key{}, at)
	}
	return ctx
}

// Ends is true when n blocks are not to be shown with ctx. The log says why, once for a page with all that is inside of it: entries
// that refer to each other are nothing unusual.
func Ends(ctx context.Context, n int) bool {
	at, ok := ctx.Value(key{}).(place)
	if !ok {
		return false
	}
	level, said := slog.LevelInfo, &at.whole.saidWhy
	if at.why == "" && len(at.chain) > 2 && at.whole.blocks.Add(int32(n)) > most {
		at.why = fmt.Sprintf("there are more than %d blocks in the pages and entries inside of others", most)
		level, said = slog.LevelWarn, &at.whole.saidEnough
	}
	if at.why == "" {
		return false
	}
	if said.CompareAndSwap(false, true) {
		way := make([]string, len(at.chain))
		for i, t := range at.chain {
			way[i] = t.String()
		}
		logs.Default().Log(ctx, level, "gotail: blocks left out", "because", at.why, "where", strings.Join(way, " > "))
	}
	return true
}
