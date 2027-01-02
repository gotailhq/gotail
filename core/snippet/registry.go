// Package snippet registers content types that the admin manages outside the page tree. The guide https://gotail.org/guides/snippets/ shows
// what they can do.
package snippet

import (
	"fmt"
	"reflect"
	"slices"
	"sync"

	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/tidy"
)

// FieldGroup is one panel of the edit form: a heading and the fields under it, named by
// Go field name or json tag. A field in no panel is hidden; an empty Title shows no
// heading. A plain string field is required, a *string one is optional.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// checkFields panics on wrong field names or defaults, so a mistake fails at registration.
func checkFields(table string, t reflect.Type, reg *Registration) {
	for _, name := range reg.ListFields() {
		if _, ok := formfield.FindAny(t, name); !ok {
			panic(fmt.Sprintf("snippet: table %q lists unknown field %q", table, name))
		}
	}
	checkFilters(table, t, reg.Filters())
	groups, defaults := reg.EditFields(), reg.Defaults()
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
		if len(groups) > 0 && !shown[f.Name] {
			formfield.CheckHidden(fmt.Sprintf("snippet: table %q", table), f)
		}
	}
	for name, val := range defaults {
		f, ok := formfield.Find(t, name)
		if !ok {
			panic(fmt.Sprintf("snippet: table %q Defaults lists %q, which is not in the form", table, name))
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

// SnippetInterface is implemented by every snippet model. It may have those of Optional too.
type SnippetInterface interface {
	TableName() string
	DisplayName() string // Plural name for the admin menu, e.g. "Authors"
}

type Optional interface {
	// String is what an entry is called in the admin. By default that is the first column of the list. It should only use the fields of
	// the entry, because lists and choosers ask every one of theirs.
	String() string
	ListFields() []string     // Fields shown in the list; by default the name
	Filters() []Filter        // What the list can be narrowed by
	EditFields() []FieldGroup // Grouped fields for the edit form; by default all fields but a *uint such as RoomID for Room *Room
	Meta() SnippetMeta
	// Defaults pre-fills the form of a new snippet, keyed by Go field name or json tag.
	Defaults() map[string]any
	// TemplatePath names the template of {{.Author.HTML}}, where {{.}} is the snippet. By default that shows its texts.
	TemplatePath() string
}

// Registration is a registered snippet type. DisplayName falls back to the table name.
type Registration struct {
	Proto       SnippetInterface
	New         func() any // fresh instance via reflect.New
	Meta        SnippetMeta
	DisplayName string
	key         lookup.Key
	firstText   []string
	hasName     bool
}

func (r *Registration) ID(row any) uint { return r.key.Get(row) }

// HasName reports whether the type has a String method.
func (r *Registration) HasName() bool { return r.hasName }

// Name is what the String method says about a row, in one line, or nothing without that method.
func (r *Registration) Name(row any) string {
	if !r.hasName {
		return ""
	}
	return tidy.Text(fmt.Sprint(row)) // which survives a panic
}

// ListFields returns the columns of the list. There are none when it only has the name from the String method.
func (r *Registration) ListFields() []string {
	if m, ok := r.Proto.(interface{ ListFields() []string }); ok {
		return m.ListFields()
	}
	if r.hasName {
		return nil
	}
	return r.firstText
}

func (r *Registration) EditFields() []FieldGroup {
	if m, ok := r.Proto.(interface{ EditFields() []FieldGroup }); ok {
		return m.EditFields()
	}
	return nil
}

func (r *Registration) Defaults() map[string]any {
	if m, ok := r.Proto.(interface{ Defaults() map[string]any }); ok {
		return m.Defaults()
	}
	return nil
}

var (
	regMu    sync.RWMutex
	snippets = map[string]*Registration{}
	inOrder  []*Registration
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
	formfield.CheckFields(t)
	formfield.CheckMethods(model, reflect.TypeFor[Optional]())
	key, err := lookup.KeyOf(model)
	if err != nil {
		panic(fmt.Sprintf("snippet: table %q: %v", table, err))
	}
	reg := &Registration{
		Proto:       model,
		New:         func() any { return reflect.New(t).Interface() },
		DisplayName: displayName,
		key:         key,
	}
	if m, ok := model.(interface{ Meta() SnippetMeta }); ok {
		reg.Meta = m.Meta()
	}
	_, reg.hasName = reg.New().(fmt.Stringer)
	var named []string
	for _, g := range reg.EditFields() {
		named = append(named, g.Fields...)
	}
	formfield.HideKeys(t, named...)
	for _, f := range formfield.Of(t) {
		if f.Type.Kind() == reflect.String && reg.firstText == nil {
			reg.firstText = []string{f.Name}
		}
	}
	checkFields(table, t, reg)

	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := snippets[table]; exists {
		panic(fmt.Sprintf("snippet: table %q already registered", table))
	}
	snippets[table], inOrder = reg, append(inOrder, reg)
	return reg
}

func LookupSnippet(table string) (*Registration, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	r, ok := snippets[table]
	return r, ok
}

// AllSnippets returns the types in the order in which they were registered, as the admin shows them.
func AllSnippets() []*Registration {
	regMu.RLock()
	defer regMu.RUnlock()
	return slices.Clone(inOrder)
}

// ResetSnippets clears the registry. Intended for tests.
func ResetSnippets() {
	regMu.Lock()
	defer regMu.Unlock()
	snippets, inOrder = map[string]*Registration{}, nil
}
