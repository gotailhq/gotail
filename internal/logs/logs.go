// Package logs has the logger for code that nobody has given one.
package logs

import (
	"cmp"
	"log/slog"
	"sync/atomic"
)

var chosen atomic.Pointer[slog.Logger]

// UseDefault sets the logger, for the whole process. nil means slog.Default.
func UseDefault(l *slog.Logger) { chosen.Store(l) }

func Default() *slog.Logger { return cmp.Or(chosen.Load(), slog.Default()) }
