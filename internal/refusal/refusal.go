// Package refusal marks errors that are written for the people who use the admin.
package refusal

import "fmt"

// Error says in whole sentences why something was refused.
type Error struct {
	Field string // the form field to blame, if any
	Taken bool   // something else has the value already
	text  string
}

func (e *Error) Error() string { return e.text }

func New(format string, args ...any) error { return On("", format, args...) }

func On(field, format string, args ...any) error {
	return &Error{Field: field, text: fmt.Sprintf(format, args...)}
}

func Taken(field, format string, args ...any) error {
	return &Error{Field: field, Taken: true, text: fmt.Sprintf(format, args...)}
}
