//go:build !windows

package terminal

import "os"

const Tick = "✓"

// isTerminal reports whether f is a window that people look at.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
}
