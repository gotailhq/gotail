package terminal

import (
	"os"

	"golang.org/x/sys/windows"
)

// Tick is one that the fonts of older windows have, too.
const Tick = "√"

// isTerminal reports whether f is a window that people look at. An old one shows colours only when it is asked to.
func isTerminal(f *os.File) bool {
	var mode uint32
	window := windows.Handle(f.Fd())
	return windows.GetConsoleMode(window, &mode) == nil && windows.SetConsoleMode(window, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
