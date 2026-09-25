package page

import (
	"fmt"
	"reflect"
)

// Edit form panels.
//
// A page type's own fields are laid out by the framework: the title first, then
// every field the type declares, in struct order. A type that wants something
// else implements Editable and says which fields go where, grouped under
// headings. Panels are sections inside a tab, never tabs of their own: the
// editor's tabs are the framework's two — Content and Promote — and a page type
// fills them instead of restructuring them.
//
// A snippet type declares its form the same way (snippet.Editable, the same
// FieldGroup shape). A snippet has one card where a page has its Content tab, so
// the method carries the same name and means the same thing.

// FieldGroup is one panel of an edit form: a heading, and the fields under it, in
// the order they are written. An empty Title renders the fields without a
// heading. Names may be Go field names or json tag names.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// Editable is implemented by a page type that lays its own fields out in panels
// instead of taking the default. The two tabs are declared separately and either
// one may be left alone — a type with something to say about Content says it
// without having to mention Promote at all.
type Editable interface {
	// EditFields describes the Content tab: the panels its fields appear in, in
	// order. Declaring it replaces the default (the title, then every field of the
	// type, flat); the fields it does not list are hidden from the form. The
	// framework's own fields may be listed to place them, and the title has to be:
	// a declared Content tab names it once, in whichever panel it belongs, so the
	// title is where the declaration says and not wherever the framework would
	// have put it.
	EditFields() []FieldGroup
}

// Promotable is implemented by a page type that lays the Promote tab out itself,
// replacing what it would otherwise hold (the slug and the SEO fields). A type
// adding to that tab lists the framework fields it wants to keep alongside its
// own; one that names none of them hides them, which is how a project turns off
// the SEO fields it does not use.
type Promotable interface {
	PromoteFields() []FieldGroup
}

// EditPanels returns the panels a page type declares for its two tabs. A type
// that declares neither — or only one — answers nil for the other.
func EditPanels(proto PageInterface) (content, promote []FieldGroup) {
	if e, ok := proto.(Editable); ok {
		content = e.EditFields()
	}
	if p, ok := proto.(Promotable); ok {
		promote = p.PromoteFields()
	}
	return content, promote
}

// frameworkFormFields are the form fields the editor owns rather than the page
// type: the title in Content, the slug and the SEO fields in Promote. A panel may
// place them, but they are not the type's to invent.
//
// They are named here so a panel's typo fails at registration; the admin builds
// the fields themselves (with their labels and help text). One test keeps the two
// in step: it asserts that every field pageFormFields emits is a name this list
// accepts, so a framework field added later cannot quietly become unplaceable.
var frameworkFormFields = [][2]string{
	{"title", "Title"},
	{"slug", "Slug"},
	{"meta_title", "MetaTitle"},
	{"meta_description", "MetaDescription"},
	{"og_title", "OGTitle"},
	{"og_description", "OGDescription"},
	{"og_image_id", "OGImageID"},
	{"canonical_url", "CanonicalURL"},
	{"no_index", "NoIndex"},
}

// KnownFormField reports whether name is a field the page edit form can offer,
// in either spelling. It is what panel validation checks against, and what the
// admin's tests use to keep this list honest.
func KnownFormField(name string) bool {
	_, ok := formFieldNames(nil)[name]
	return ok
}

// FieldName resolves a name a panel may use — a Go field name or a json tag — to
// the form name the editor keys that field by, and reports whether it names a
// field of this type or of the framework at all. "Body" answers "body", true; a
// typo answers "", false.
func FieldName(proto PageInterface, name string) (string, bool) {
	canonical, ok := formFieldNames(proto)[name]
	return canonical, ok
}

// checkPanels validates a type's panels against the fields its form can offer, at
// registration, so a typo fails where it was written instead of silently hiding a
// field from the form. It refuses a name the form would never offer, the same
// field in both tabs, a required field of the type left out, and a declared
// Content tab that leaves the title to the framework. It is the same fail-fast
// check snippet types make (see snippet.checkEditFields).
func checkPanels(proto PageInterface) {
	content, promote := EditPanels(proto)
	if len(content) == 0 && len(promote) == 0 {
		return
	}
	ct := proto.ContentType()

	// Every field is named once, across both tabs, in one spelling or the other.
	seen := map[string]string{}
	for _, tab := range []struct {
		method string
		groups []FieldGroup
	}{{"EditFields", content}, {"PromoteFields", promote}} {
		for _, g := range tab.groups {
			for _, name := range g.Fields {
				canonical, ok := formFieldNames(proto)[name]
				if !ok {
					panic(fmt.Sprintf("page: %s %s lists unknown field %q", ct, tab.method, name))
				}
				if where, dup := seen[canonical]; dup {
					panic(fmt.Sprintf("page: %s lists field %q twice (%s and %s)", ct, canonical, where, tab.method))
				}
				seen[canonical] = tab.method
			}
		}
	}

	// A declaration is the form: a required field it leaves out could never be
	// satisfied, so the form would be quietly unsavable.
	if len(content) == 0 {
		return
	}
	for _, name := range requiredFormFields(proto) {
		if _, listed := seen[name]; !listed {
			panic(fmt.Sprintf("page: %s EditFields hides required field %q", ct, name))
		}
	}

	// The title is the one framework field a declaration has to place. The other
	// framework fields can be left out, and leaving one out hides it, which is
	// visible in the form and stands on its own (the admin writes only what the
	// form sent, so the stored value survives). The title cannot be hidden: a page
	// that cannot be named is not editable, so the admin would put the field back
	// — and then the form shows a field the declaration never asked for, which
	// reads as a framework bug rather than as a declaration that forgot one.
	if _, listed := seen["title"]; !listed {
		panic(fmt.Sprintf("page: %s EditFields does not place the title, which every form offers: name it in the panel it belongs to (an empty group heading keeps it on top of the tab), or drop EditFields to keep the default layout", ct))
	}
}

// formFieldNames maps every spelling a panel may use to the canonical (json) name
// of the field it means: the type's own fields when proto is given, plus the
// framework's. Both error on the same side — an unknown name is absent, so a
// caller can refuse it.
func formFieldNames(proto PageInterface) map[string]string {
	names := map[string]string{}
	for _, pair := range frameworkFormFields {
		names[pair[0]] = pair[0] // the json name is the canonical one
		names[pair[1]] = pair[0]
	}
	if proto == nil {
		return names
	}
	t := reflect.ValueOf(proto).Elem().Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		canonical := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			canonical = tag
		}
		names[f.Name] = canonical
		names[canonical] = canonical
	}
	return names
}

// requiredFormFields names the fields of the type itself that the form has to
// offer: a plain string by the gorm nullability convention. The framework's own
// fields are never in here — leaving one out of a panel hides it, and the stored
// value stands (the admin writes only what a form sent), so only a type's own
// required field makes a form unsavable. The title is the one framework field on
// the other side of that line, because it cannot be hidden at all; checkPanels
// holds it to a rule of its own.
func requiredFormFields(proto PageInterface) []string {
	var out []string
	t := reflect.ValueOf(proto).Elem().Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous || f.Type.Kind() != reflect.String {
			continue
		}
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			out = append(out, tag)
			continue
		}
		out = append(out, f.Name)
	}
	return out
}
