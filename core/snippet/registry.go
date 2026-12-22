// Package snippet registers content types that the admin manages outside the page tree.
package snippet

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"sync"
)

// FieldGroup is one panel of the edit form: a heading and the fields under it, named by
// Go field name or json tag. A field in no panel is hidden; an empty Title shows no
// heading. A plain string field is required, a *string one is optional.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// reservedFieldNames never appear in a form. Keep in step with admin's skipFieldNames.
var reservedFieldNames = map[string]bool{
	"ID": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true,
	"BasePage": true, "SEOFields": true, "Data": true,
}

// formField finds a form field of t by Go name or json tag.
func formField(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous || reservedFieldNames[f.Name] {
			continue
		}
		if f.Name == name {
			return f, true
		}
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" && tag == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

func hasFormField(t reflect.Type, name string) bool {
	_, ok := formField(t, name)
	return ok
}

// defaultAssignable accepts t's own type, or a signed integer that fits a sized integer.
func defaultAssignable(t reflect.Type, val any) bool {
	if val == nil {
		return true
	}
	dv := reflect.ValueOf(val)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	vt := dv.Type()
	if vt == t {
		return true
	}
	if !isIntKind(vt.Kind()) || !(isIntKind(t.Kind()) || isUintKind(t.Kind())) {
		return false
	}
	var n int64
	if isUintKind(vt.Kind()) {
		n = int64(dv.Uint())
	} else {
		n = dv.Int()
	}
	switch t.Kind() {
	case reflect.Int8:
		return n >= math.MinInt8 && n <= math.MaxInt8
	case reflect.Int16:
		return n >= math.MinInt16 && n <= math.MaxInt16
	case reflect.Int32:
		return n >= math.MinInt32 && n <= math.MaxInt32
	case reflect.Int64:
		return true
	case reflect.Uint8:
		return n >= 0 && n <= math.MaxUint8
	case reflect.Uint16:
		return n >= 0 && n <= math.MaxUint16
	case reflect.Uint32:
		return n >= 0 && n <= math.MaxUint32
	case reflect.Uint64:
		if isUintKind(vt.Kind()) {
			return true
		}
		return n >= 0
	}
	return false
}

func isIntKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return true
	}
	return false
}

func isUintKind(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// checkDefaults panics on a wrong Defaults entry, so a mistake fails at registration.
func checkDefaults(table string, t reflect.Type, groups []FieldGroup, defaults map[string]any) {
	if len(defaults) == 0 {
		return
	}
	listed := map[string]bool{}
	for _, g := range groups {
		for _, n := range g.Fields {
			listed[n] = true
		}
	}
	for name, val := range defaults {
		f, ok := formField(t, name)
		if !ok {
			panic(fmt.Sprintf("snippet: table %q Defaults lists unknown field %q", table, name))
		}
		if len(groups) > 0 {
			inPanels := listed[f.Name]
			if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
				inPanels = inPanels || listed[tag]
			}
			if !inPanels {
				panic(fmt.Sprintf("snippet: table %q Defaults covers field %q hidden by EditFields", table, f.Name))
			}
		}
		if val != nil && !defaultAssignable(f.Type, val) {
			panic(fmt.Sprintf("snippet: table %q Defaults value for %q has type %s, field expects %s", table, name, reflect.TypeOf(val), f.Type))
		}
	}
}

// checkEditFields panics on wrong panels, so a mistake fails at registration.
func checkEditFields(table string, t reflect.Type, groups []FieldGroup) {
	names := map[string]bool{}
	for _, g := range groups {
		for _, n := range g.Fields {
			if names[n] {
				panic(fmt.Sprintf("snippet: table %q lists field %q more than once", table, n))
			}
			names[n] = true
		}
	}
	for name := range names {
		if !hasFormField(t, name) {
			panic(fmt.Sprintf("snippet: table %q EditFields lists unknown field %q", table, name))
		}
	}
	if len(groups) == 0 {
		return // no panels: every field is offered, so nothing is hidden
	}
	// A hidden required field could never be filled in, so the row could not be saved.
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous || reservedFieldNames[f.Name] {
			continue
		}
		required := f.Type.Kind() != reflect.Pointer && f.Type.Kind() == reflect.String
		if !required {
			continue
		}
		listed := names[f.Name]
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			listed = listed || names[tag]
		}
		if !listed {
			panic(fmt.Sprintf("snippet: table %q EditFields hides required field %q", table, f.Name))
		}
	}
}

// SnippetMeta is how the admin presents a snippet type. Icon is a PNG or SVG path under
// the static directory; Direct gives the type its own sidebar entry under Content.
type SnippetMeta struct {
	Icon        string
	DisableIcon bool
	Direct      bool
	Description string
}

// SnippetInterface is implemented by every snippet model. It holds only metadata.
type SnippetInterface interface {
	TableName() string
	DisplayName() string      // Plural name for the admin menu, e.g. "Authors"
	ListFields() []string     // Fields shown in the list view
	SearchFields() []string   // Not used: the admin searches ListFields
	EditFields() []FieldGroup // Grouped fields for the edit form
	Meta() SnippetMeta        // Admin presentation metadata (zero value is fine)
	// Defaults pre-fills the form of a new snippet, keyed by Go field name or json tag.
	Defaults() map[string]any
}

// Registration is a registered snippet type. DisplayName falls back to the table name.
type Registration struct {
	Proto       SnippetInterface
	New         func() any // fresh instance via reflect.New
	Meta        SnippetMeta
	DisplayName string
}

var (
	regMu    sync.RWMutex
	snippets = map[string]*Registration{}
)

// RegisterSnippet registers a snippet model under its table name.
func RegisterSnippet(model SnippetInterface) *Registration {
	if model == nil {
		panic("snippet: cannot register nil model")
	}
	table := model.TableName()
	if table == "" {
		panic("snippet: model has empty TableName()")
	}

	displayName := model.DisplayName()
	if displayName == "" {
		displayName = table
	}

	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	checkEditFields(table, t, model.EditFields())
	checkDefaults(table, t, model.EditFields(), model.Defaults())
	reg := &Registration{
		Proto:       model,
		New:         func() any { return reflect.New(t).Interface() },
		Meta:        model.Meta(),
		DisplayName: displayName,
	}

	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := snippets[table]; exists {
		panic(fmt.Sprintf("snippet: table %q already registered", table))
	}
	snippets[table] = reg
	return reg
}

// LookupSnippet returns the registration for a table name.
func LookupSnippet(table string) (*Registration, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	r, ok := snippets[table]
	return r, ok
}

// AllSnippets returns all registrations sorted by display name.
func AllSnippets() []*Registration {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]*Registration, 0, len(snippets))
	for _, r := range snippets {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DisplayName < out[j].DisplayName })
	return out
}

// ResetSnippets clears the registry. Intended for tests.
func ResetSnippets() {
	regMu.Lock()
	defer regMu.Unlock()
	snippets = map[string]*Registration{}
}
