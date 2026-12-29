package terminal

import (
	"os"
	"slices"
	"unsafe"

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

var peek = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekConsoleInputW")

// IsMoreWaiting reports whether somebody has pasted more lines than the one that has started this program. The old command
// prompt leaves them to it.
func IsMoreWaiting(f *os.File) bool {
	type event struct { // INPUT_RECORD with a key
		kind    uint16
		_       uint16
		isDown  int32
		_, _, _ uint16
		letter  uint16
		_       uint32
	}
	window, n := windows.Handle(f.Fd()), uint32(0)
	if windows.GetNumberOfConsoleInputEvents(window, &n) != nil || n == 0 {
		return false
	}
	events := make([]event, n)
	if ok, _, _ := peek.Call(uintptr(window), uintptr(unsafe.Pointer(&events[0])), uintptr(n), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return false
	}
	return slices.ContainsFunc(events[:n], func(e event) bool { return e.kind == 1 && e.isDown != 0 && e.letter != 0 })
}
