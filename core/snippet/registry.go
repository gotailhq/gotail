// Package snippet registers content types that the admin manages outside the page tree.
package snippet

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"sync"

	"github.com/gotailhq/gotail/internal/formfield"
	"github.com/gotailhq/gotail/internal/lookup"
)

// FieldGroup is one panel of the edit form: a heading and the fields under it, named by
// Go field name or json tag. A field in no panel is hidden; an empty Title shows no
// heading. A plain string field is required, a *string one is optional.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// checkFields panics on wrong field names or defaults, so a mistake fails at registration.
func checkFields(table string, t reflect.Type, model SnippetInterface) {
	for _, name := range append(slices.Clone(model.ListFields()), model.SearchFields()...) {
		if _, ok := formfield.FindAny(t, name); !ok {
			panic(fmt.Sprintf("snippet: table %q lists or searches unknown field %q", table, name))
		}
	}
	groups, defaults := model.EditFields(), model.Defaults()
	shown := map[string]bool{}
	for _, g := range groups {
		for _, name := range g.Fields {
			f, ok := formfield.Find(t, name)
			if !ok {
				panic(fmt.Sprintf("snippet: table %q EditFields lists unknown field %q", table, name))
			}
			if shown[f.Name] {
				panic(fmt.Sprintf("snippet: table %q lists field %q more than once", table, name))
			}
			shown[f.Name] = true
		}
	}
	for _, f := range formfield.Of(t) {
		if len(groups) > 0 && formfield.Required(f) && !shown[f.Name] {
			panic(fmt.Sprintf("snippet: table %q EditFields hides required field %q", table, f.Name))
		}
	}
	for name, val := range defaults {
		f, ok := formfield.Find(t, name)
		if !ok {
			panic(fmt.Sprintf("snippet: table %q Defaults lists unknown field %q", table, name))
		}
		if len(groups) > 0 && !shown[f.Name] {
			panic(fmt.Sprintf("snippet: table %q Defaults covers field %q hidden by EditFields", table, f.Name))
		}
		if _, ok := formfield.Convert(f.Type, val); val != nil && !ok {
			panic(fmt.Sprintf("snippet: table %q Defaults value %v for %q does not fit a %s", table, val, name, f.Type))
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
	SearchFields() []string   // Fields the admin searches; nil means ListFields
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
	key         lookup.Key
}

func (r *Registration) ID(row any) uint { return r.key.Get(row) }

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
	formfield.CheckEmbedded(t)
	checkFields(table, t, model)
	key, err := lookup.KeyOf(model)
	if err != nil {
		panic(fmt.Sprintf("snippet: table %q: %v", table, err))
	}
	reg := &Registration{
		Proto:       model,
		New:         func() any { return reflect.New(t).Interface() },
		Meta:        model.Meta(),
		DisplayName: displayName,
		key:         key,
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
