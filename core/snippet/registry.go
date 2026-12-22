// Package snippet provides the generic CRUD abstraction for content managed
// outside the page tree. A model registers itself as a
// snippet and gains an admin list/edit UI plus a typed repository for
// programmatic access.
package snippet

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"sync"
)

// FieldGroup is one panel of the snippet edit form, Wagtail-style: a heading
// plus the model's field names in display order. A field not listed in any
// group is hidden from the form; an empty Title orders and hides fields
// without adding a heading. Widget and value come from the model's struct
// definition, so only the field names are needed; per-field display label
// and help text use the label/help struct tags. Required-ness follows gorm's
// nullability convention: a plain string field is required, *string makes it
// optional.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// reservedFieldNames are bookkeeping fields that can never appear in an edit
// form; they must not be listed in EditFields. Mirrors admin.skipFieldNames.
var reservedFieldNames = map[string]bool{
	"ID": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true,
	"BasePage": true, "SEOFields": true, "Data": true,
}

// formField finds an exported, form-eligible field of t by Go name or JSON
// tag.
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

// hasFormField reports whether name names an exported, form-eligible field of
// t: either its Go name or its JSON tag.
func hasFormField(t reflect.Type, name string) bool {
	_, ok := formField(t, name)
	return ok
}

// defaultAssignable reports whether val can be written to a field of type t:
// the exact type (after dereferencing pointers), or an integer value that
// fits the field's integer width. A nil val is treated as absent.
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
		n = int64(dv.Uint()) // a uint64 above MaxInt64 wraps negative; only a uint64 target accepts it, handled below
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

// checkDefaults validates Defaults() against the model's struct fields so a
// typo or wrong type fails fast at registration: an unknown key, a field
// hidden by EditFields panels, and a value that cannot be written to the
// field's type all panic.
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

// checkEditFields validates EditFields() against the model's struct fields so
// a typo fails fast at registration instead of silently hiding a field from
// the form.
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
	// A panel declaration is the whole form description: a required field left
	// out could never be satisfied, so fail fast instead of breaking saves.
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

// SnippetMeta is the admin presentation metadata for a snippet type: an
// optional icon — a path relative to the project's static directory (PNG or
// SVG), served at /static/<icon> and shown next to the type in the snippets
// directory; when it is empty the section's default glyph is shown, and
// DisableIcon disables the row icon entirely. Direct gives the type its own
// entry in the sidebar's Content group instead of listing it under Snippets.
type SnippetMeta struct {
	Icon        string
	DisableIcon bool
	Direct      bool
	Description string
}

// SnippetInterface marks a model as manageable in the admin outside the page
// tree. The interface carries only metadata; all persistence goes through the
// generic Repository.
type SnippetInterface interface {
	TableName() string
	DisplayName() string      // Plural name for the admin menu, e.g. "Authors"
	ListFields() []string     // Fields shown in the list view
	SearchFields() []string   // Fields searched by the admin search box
	EditFields() []FieldGroup // Grouped fields for the edit form
	Meta() SnippetMeta        // Admin presentation metadata (zero value is fine)
	// Defaults pre-fills the new form with natural Go values, keyed by form
	// field name (the json tag). nil means no defaults; only new forms are
	// affected — the edit form always shows stored values.
	Defaults() map[string]any
}

// Registration is a registered snippet type: its prototype, a factory for
// fresh instances, and its presentation metadata. DisplayName falls back to
// the table name when the model does not provide one.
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

// RegisterSnippet registers a snippet model under its table name. All admin
// presentation metadata comes from the model itself (DisplayName() and
// Meta()); empty values are fine. The factory allocates fresh instances via
// reflection, so the caller's prototype is never mutated by CRUD operations.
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
