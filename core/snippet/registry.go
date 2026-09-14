// Package snippet provides the generic CRUD abstraction for content managed
// outside the page tree. A model registers itself as a
// snippet and gains an admin list/edit UI plus a typed repository for
// programmatic access.
package snippet

import (
	"fmt"
	"reflect"
	"sort"
	"sync"
)

// FieldGroup is one panel of the snippet edit form, Wagtail-style: a heading
// plus the model's field names in display order. A field not listed in any
// group is hidden from the form; an empty Title orders and hides fields
// without adding a heading. Widget, label and value come from the model's
// struct definition, so only the field names are needed. Required-ness
// follows gorm's nullability convention: a plain string field is required,
// *string makes it optional.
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

// hasFormField reports whether name names an exported, form-eligible field of
// t: either its Go name or its JSON tag.
func hasFormField(t reflect.Type, name string) bool {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous || reservedFieldNames[f.Name] {
			continue
		}
		if f.Name == name {
			return true
		}
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" && tag == name {
			return true
		}
	}
	return false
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
	DisplayName() string    // Plural name for the admin menu, e.g. "Authors"
	ListFields() []string    // Fields shown in the list view
	SearchFields() []string  // Fields searched by the admin search box
	EditFields() []FieldGroup // Grouped fields for the edit form
	Meta() SnippetMeta       // Admin presentation metadata (zero value is fine)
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
	regMu     sync.RWMutex
	snippets  = map[string]*Registration{}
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
