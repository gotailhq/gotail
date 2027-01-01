package search

import (
	"reflect"
	"slices"
	"strings"

	"gotail.org/internal/formfield"
	"gotail.org/internal/tidy"
)

// Text returns the words in a value's exported fields. A field with a Text method
// supplies its own; a reference to another object is only an id and adds nothing.
func Text(v any) string {
	var parts []string
	walkText(reflect.ValueOf(v), &parts, 0)
	return strings.Join(parts, " ")
}

// textValue is a field that knows its own searchable text, such as a StreamField.
type textValue interface{ Text() string }

// maxTextDepth stops a pointer cycle from being walked forever.
const maxTextDepth = 8

func walkText(v reflect.Value, parts *[]string, depth int) {
	if !v.IsValid() || depth > maxTextDepth {
		return
	}
	if v.Kind() == reflect.Interface {
		if !v.IsNil() {
			walkText(v.Elem(), parts, depth)
		}
		return
	}
	if v.CanInterface() {
		if s, ok := ownText(v); ok {
			if s != "" {
				*parts = append(*parts, s)
			}
			return
		}
	}

	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			walkText(v.Elem(), parts, depth)
		}
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() || isBookkeeping(f) || !formfield.IsInSearch(f) {
				continue
			}
			walkText(v.Field(i), parts, depth+1)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkText(v.Index(i), parts, depth+1)
		}
	case reflect.Map:
		var values []string // in one order, or the text would look like another one each time
		for _, k := range v.MapKeys() {
			var one []string
			walkText(v.MapIndex(k), &one, depth+1)
			values = append(values, strings.Join(one, " "))
		}
		slices.Sort(values)
		*parts = append(*parts, slices.DeleteFunc(values, func(s string) bool { return s == "" })...)
	case reflect.String:
		if s := tidy.Text(v.String()); s != "" {
			*parts = append(*parts, s)
		}
	}
}

// ownText returns the value's own Text(), which may be defined on its address. ok is false when it has none.
func ownText(v reflect.Value) (text string, ok bool) {
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return "", false
	}
	t, ok := v.Interface().(textValue)
	if !ok && v.Kind() != reflect.Pointer && v.CanAddr() && v.Addr().CanInterface() {
		t, ok = v.Addr().Interface().(textValue)
	}
	if !ok {
		return "", false
	}
	return tidy.Text(t.Text()), true
}

// namedFields returns a model's heading and the rest of its text.
func namedFields(model any) (title, body string) {
	rv := reflect.ValueOf(model)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "", ""
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return "", ""
	}
	var parts []string
	walkText(rv, &parts, 0)
	body = strings.Join(parts, " ")
	if head := titleField(rv); head != "" {
		// Do not repeat the heading at the start of the body.
		if rest, ok := strings.CutPrefix(body, head); ok {
			body = rest
		}
		return head, strings.TrimSpace(body)
	}
	return "", strings.TrimSpace(body)
}

func titleField(rv reflect.Value) string {
	t := rv.Type()
	for _, want := range []string{"Title", "Name", "DisplayName"} {
		f, ok := t.FieldByName(want)
		if !ok || !f.IsExported() || f.Type.Kind() != reflect.String || !formfield.IsInSearch(f) {
			continue
		}
		if s := tidy.Text(rv.FieldByIndex(f.Index).String()); s != "" {
			return s
		}
	}
	return ""
}

// isBookkeeping reports whether a field is left out of the index, by its name.
func isBookkeeping(f reflect.StructField) bool {
	switch f.Name {
	case "Document", "Image":
		return !f.Anonymous // a model of the project embeds that of GoTail, with all its texts
	case "ID", "BaseID", "ObjectID", "IsSuperuser", "IsActive", "PasswordHash",
		"CreatedAt", "UpdatedAt", "DeletedAt", "LastLoginAt",
		"PublishedAt", "FirstPublishedAt", "LastPublishedAt", "LatestRevisionID", "ParentID",
		"SortOrder", "NumChild", "Depth",
		"Path", "Slug", "ContentType", "Live",
		"HasUnpublishedChanges", "NoIndex", "CanonicalURL",
		"OGImageID", "FocalPointX", "FocalPointY", "UploadedBy",
		"Width", "Height", "FileSize", "MimeType", "File",
		"ImageID", "DocumentID", "PageID", "BasePage", "SEOFields":
		return true
	}
	return false
}
