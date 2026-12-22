package search

import (
	"reflect"
	"regexp"
	"strings"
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
		if s := ownText(v); s != "" {
			*parts = append(*parts, s)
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
			if !f.IsExported() || isBookkeeping(f.Name) {
				continue
			}
			walkText(v.Field(i), parts, depth+1)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkText(v.Index(i), parts, depth+1)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			walkText(v.MapIndex(k), parts, depth+1)
		}
	case reflect.String:
		if s := cleanText(v.String()); s != "" {
			*parts = append(*parts, s)
		}
	}
}

// ownText returns the value's own Text(), which may be defined on its address.
func ownText(v reflect.Value) string {
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return ""
	}
	if t, ok := v.Interface().(textValue); ok {
		return cleanText(t.Text())
	}
	if v.Kind() != reflect.Pointer && v.CanAddr() && v.Addr().CanInterface() {
		if t, ok := v.Addr().Interface().(textValue); ok {
			return cleanText(t.Text())
		}
	}
	return ""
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
		if !ok || !f.IsExported() || f.Type.Kind() != reflect.String {
			continue
		}
		if s := cleanText(rv.FieldByIndex(f.Index).String()); s != "" {
			return s
		}
	}
	return ""
}

// isBookkeeping reports whether a field with this name is left out of the index.
func isBookkeeping(name string) bool {
	switch name {
	case "ID", "BaseID", "ObjectID", "IsSuperuser", "IsActive", "PasswordHash",
		"CreatedAt", "UpdatedAt", "DeletedAt", "LastLoginAt",
		"FirstPublishedAt", "LastPublishedAt", "LatestRevisionID",
		"SortOrder", "NumChild", "Depth",
		"Path", "Slug", "ContentType", "Live",
		"HasUnpublishedChanges", "NoIndex", "CanonicalURL",
		"OGImageID", "FocalPointX", "FocalPointY", "UploadedBy",
		"Width", "Height", "FileSize", "MimeType", "File",
		"ImageID", "DocumentID", "PageID", "Document", "Image", "BasePage", "SEOFields":
		return true
	}
	return false
}

var (
	// elementContent matches a script or style element whole: its contents are not shown.
	htmlTags       = regexp.MustCompile(`(?s)<[^>]*>`)
	elementContent = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)>`)
	spaceRuns      = regexp.MustCompile(`\s+`)
)

// cleanText collapses whitespace and strips HTML, so that markup is not searchable.
func cleanText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.ContainsAny(s, "<>") {
		s = elementContent.ReplaceAllString(s, " ")
		s = htmlTags.ReplaceAllString(s, " ")
	}
	return strings.TrimSpace(spaceRuns.ReplaceAllString(s, " "))
}
