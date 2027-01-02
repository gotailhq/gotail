package snippet

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/internal/formfield"
	"gotail.org/internal/slugs"
)

// Filter narrows the list of a snippet in the admin, by a field or by a condition:
//
//	func (Order) Filters() []snippet.Filter {
//		return []snippet.Filter{{Field: "Status"}, {Name: "Overdue", Where: overdue}}
//	}
//
//	func overdue(db *gorm.DB) *gorm.DB { return db.Where("paid = ? AND due < ?", false, time.Now()) }
type Filter struct {
	// Field has a type with Choices, or is a bool, a time.Time, a reference, or a list of choices or references.
	Field string
	// Name is what editors read. By default, that is the label of the field.
	Name string
	// Where is a scope of GORM, which an editor turns on and off. The program tries it at the start, and stops when the database refuses it.
	Where func(db *gorm.DB) *gorm.DB
}

// inAddress are the names that the address of a list has already.
var inAddress = []string{"q", "page", "per-page", "ids", "by"}

// Param is what the address of the list calls the filter: "status".
func (f Filter) Param() string {
	name := cmp.Or(f.Field, f.Name)
	param := cmp.Or(slugs.Of(name), strings.ToLower(name))
	if slices.Contains(inAddress, param) {
		param += "-is"
	}
	return param
}

// Filters returns what the list can be narrowed by.
func (r *Registration) Filters() []Filter {
	if m, ok := r.Proto.(interface{ Filters() []Filter }); ok {
		return m.Filters()
	}
	return nil
}

// checkFilters panics on a filter that could not work.
func checkFilters(table string, t reflect.Type, filters []Filter) {
	params := map[string]bool{}
	for _, f := range filters {
		name := cmp.Or(f.Name, f.Field)
		switch {
		case f.Field == "" && (f.Name == "" || f.Where == nil), f.Field != "" && f.Where != nil:
			panic(fmt.Sprintf("snippet: table %q: the filter %q needs a Field, or else a Name and a Where", table, name))
		case params[f.Param()]:
			panic(fmt.Sprintf("snippet: table %q has the filter %q twice", table, name))
		}
		params[f.Param()] = true
		if f.Field == "" {
			continue
		}
		field, ok := formfield.FindAny(t, f.Field)
		if !ok {
			panic(fmt.Sprintf("snippet: table %q has a filter for the unknown field %q", table, f.Field))
		}
		if !formfield.CanFilter(field) {
			panic(fmt.Sprintf("snippet: table %q has a filter for the field %s, a %s, and an editor could not choose one of its values: give the filter a Name and a Where", table, field.Name, field.Type))
		}
	}
}
