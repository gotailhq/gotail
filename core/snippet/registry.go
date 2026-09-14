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

// Field describes one editable field of a snippet model (admin form metadata).
type Field struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Widget   string   `json:"widget"` // "text", "textarea", "richtext", "image", "select", "date", "boolean"
	Required bool     `json:"required"`
	HelpText string   `json:"help_text"`
	Options  []string `json:"options,omitempty"` // For the "select" widget
}

// FieldGroup groups related fields under a heading in the edit form.
type FieldGroup struct {
	Title  string  `json:"title"`
	Fields []Field `json:"fields"`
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
