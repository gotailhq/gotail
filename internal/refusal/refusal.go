// Package refusal marks errors that are written for the people who use the admin.
package refusal

import "fmt"

// Error says in whole sentences why something was refused.
type Error struct{ text string }

func (e *Error) Error() string { return e.text }

func New(format string, args ...any) error {
	return &Error{text: fmt.Sprintf(format, args...)}
}
