package page

import (
	"fmt"
	"reflect"
)

// FieldGroup is one panel of an edit form: a heading and the fields under it, named by Go
// field name or json tag. An empty Title shows no heading.
type FieldGroup struct {
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// Editable is implemented by a page type that arranges its Content tab in panels.
type Editable interface {
	// EditFields returns the panels of the Content tab. A field that is not listed is
	// hidden, and the title must be listed.
	EditFields() []FieldGroup
}

// Promotable is implemented by a page type that arranges its Promote tab in panels. They
// replace the slug and SEO fields, so list the ones to keep.
type Promotable interface {
	PromoteFields() []FieldGroup
}

// EditPanels returns the panels declared for each tab, nil for a tab without any.
func EditPanels(proto PageInterface) (content, promote []FieldGroup) {
	if e, ok := proto.(Editable); ok {
		content = e.EditFields()
	}
	if p, ok := proto.(Promotable); ok {
		promote = p.PromoteFields()
	}
	return content, promote
}

// frameworkFormFields are the json and Go names of the form fields every page has.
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

// KnownFormField reports whether name is a framework field: the title, slug or SEO.
func KnownFormField(name string) bool {
	_, ok := formFieldNames(nil)[name]
	return ok
}

// FieldName resolves a Go field name or json tag to the field's form name.
func FieldName(proto PageInterface, name string) (string, bool) {
	canonical, ok := formFieldNames(proto)[name]
	return canonical, ok
}

// checkPanels panics on wrong panels, so a mistake fails at registration.
func checkPanels(proto PageInterface) {
	content, promote := EditPanels(proto)
	if len(content) == 0 && len(promote) == 0 {
		return
	}
	ct := proto.ContentType()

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

	// A hidden required field could never be filled in, so the page could not be saved.
	if len(content) == 0 {
		return
	}
	for _, name := range requiredFormFields(proto) {
		if _, listed := seen[name]; !listed {
			panic(fmt.Sprintf("page: %s EditFields hides required field %q", ct, name))
		}
	}

	// The title cannot be hidden, so the declaration has to place it.
	if _, listed := seen["title"]; !listed {
		panic(fmt.Sprintf("page: %s EditFields does not place the title, which every form offers: name it in the panel it belongs to (an empty group heading keeps it on top of the tab), or drop EditFields to keep the default layout", ct))
	}
}

// formFieldNames maps every name a panel may use to the field's form name.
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

// requiredFormFields lists the type's required fields: plain strings, not *string.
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
