package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsMoreWaiting reports whether somebody has pasted more lines than the one that has started this program. A small shell, such as the
// sh of Debian and Alpine, leaves them to it.
func IsMoreWaiting(f *os.File) bool {
	n, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCINQ)
	return err == nil && n > 0
}
