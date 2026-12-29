//go:build !windows && !linux

package terminal

import "os"

// IsMoreWaiting is for shells that leave to a program what was pasted behind it. These keep it to themselves.
func IsMoreWaiting(*os.File) bool { return false }
