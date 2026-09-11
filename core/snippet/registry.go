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

// SnippetInterface marks a model as manageable in the admin outside the page
// tree. The interface carries only metadata; all persistence goes through the
// generic Repository.
type SnippetInterface interface {
	TableName() string
	DisplayName() string    // Plural name for the admin menu, e.g. "Authors"
	ListFields() []string    // Fields shown in the list view
	SearchFields() []string  // Fields searched by the admin search box
	EditFields() []FieldGroup // Grouped fields for the edit form
}

// Config holds registration options.
type Config struct {
	DisplayName string
	MenuIcon    string
	Description string
}

// SnippetOption customizes a snippet registration.
type SnippetOption func(*Config)

// WithDisplayName overrides the display name shown in the admin menu.
func WithDisplayName(name string) SnippetOption {
	return func(c *Config) { c.DisplayName = name }
}

// WithMenuIcon sets the icon name for the admin sidebar entry.
func WithMenuIcon(icon string) SnippetOption {
	return func(c *Config) { c.MenuIcon = icon }
}

// WithDescription sets a short description shown in the admin UI.
func WithDescription(desc string) SnippetOption {
	return func(c *Config) { c.Description = desc }
}

// Registration is a registered snippet type: its prototype, a factory for
// fresh instances, and its display configuration.
type Registration struct {
	Proto  SnippetInterface
	New    func() any // fresh instance via reflect.New
	Config Config
}

var (
	regMu     sync.RWMutex
	snippets  = map[string]*Registration{}
)

// RegisterSnippet registers a snippet model under its table name. The factory
// allocates fresh instances via reflection, so the caller's prototype is never
// mutated by CRUD operations.
func RegisterSnippet(model SnippetInterface, opts ...SnippetOption) *Registration {
	if model == nil {
		panic("snippet: cannot register nil model")
	}
	table := model.TableName()
	if table == "" {
		panic("snippet: model has empty TableName()")
	}

	cfg := Config{DisplayName: model.DisplayName()}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.DisplayName == "" {
		cfg.DisplayName = table
	}

	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	reg := &Registration{
		Proto: model,
		New:   func() any { return reflect.New(t).Interface() },
		Config: cfg,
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
	sort.Slice(out, func(i, j int) bool { return out[i].Config.DisplayName < out[j].Config.DisplayName })
	return out
}

// ResetSnippets clears the registry. Intended for tests.
func ResetSnippets() {
	regMu.Lock()
	defer regMu.Unlock()
	snippets = map[string]*Registration{}
}
