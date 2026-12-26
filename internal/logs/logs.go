// Package logs has the logger for code that nobody has given one.
package logs

import (
	"cmp"
	"context"
	"log/slog"
	"sync/atomic"
)

var chosen atomic.Pointer[slog.Logger]

// UseDefault sets the logger, for the whole process. nil means slog.Default.
func UseDefault(l *slog.Logger) { chosen.Store(l) }

func Default() *slog.Logger { return cmp.Or(chosen.Load(), slog.Default()) }

type about struct{}

// About is ctx for what belongs to something, such as a page, whose id is in the log then.
func About(ctx context.Context, what string, id uint) context.Context {
	return context.WithValue(ctx, about{}, slog.Any(what, id))
}

// For is Default for ctx, see About.
func For(ctx context.Context) *slog.Logger {
	if what, ok := ctx.Value(about{}).(slog.Attr); ok {
		return Default().With(what)
	}
	return Default()
}
