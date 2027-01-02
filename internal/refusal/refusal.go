// Package refusal marks errors that are written for the people who use the admin.
package refusal

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Error says in whole sentences why something was refused.
type Error struct {
	Fields []string // the form fields to blame, if any
	Taken  bool     // something else has the value already
	text   string
	kind   error // see Like
}

func (e *Error) Error() string { return e.text }
func (e *Error) Unwrap() error { return e.kind }

// Is lets code ask for gorm.ErrDuplicatedKey, as for a unique column of any other table.
func (e *Error) Is(target error) bool { return e.Taken && target == gorm.ErrDuplicatedKey }

func New(format string, args ...any) error { return &Error{text: fmt.Sprintf(format, args...)} }

func On(field, format string, args ...any) error {
	return &Error{Fields: []string{field}, text: fmt.Sprintf(format, args...)}
}

func Taken(field, format string, args ...any) error {
	return &Error{Fields: []string{field}, Taken: true, text: fmt.Sprintf(format, args...)}
}

// Like is another text for kind, an error of this package, such as one with the value in it. errors.Is still finds kind.
func Like(kind error, format string, args ...any) error {
	e := *kind.(*Error)
	e.text, e.kind = fmt.Sprintf(format, args...), kind
	return &e
}

// Missing is for required fields that are empty, with the names and the labels of all of them.
func Missing(fields, labels []string) error {
	last, are := len(labels)-1, " is"
	text := labels[last]
	if last > 0 {
		text, are = strings.Join(labels[:last], ", ")+" and "+text, " are"
	}
	return &Error{Fields: fields, text: text + are + " required."}
}
