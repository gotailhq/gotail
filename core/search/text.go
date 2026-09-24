package search

import (
	"reflect"
	"regexp"
	"strings"
)

// Text turns a value into the words it holds, walking its exported fields.
//
// This is how a project's own fields become searchable without the project
// saying anything: the same reflection the admin's form builder uses to render
// them is what collects them here. Three shapes need more than a field read, and
// each handles itself:
//
//   - a field with a Text() method — StreamField, which knows how to read the
//     blocks it stored as JSON;
//   - rich text, which is HTML and is stripped to the words it shows;
//   - a reference to another object (an image id, a snippet ref), which
//     contributes nothing: the number is not a word, and the object it points at
//     is indexed in its own right.
func Text(v any) string {
	var parts []string
	walkText(reflect.ValueOf(v), &parts, 0)
	return strings.Join(parts, " ")
}

// textValue is implemented by a field that knows its own searchable text.
// StreamField is the one in the framework; a project may give its own types one.
type textValue interface{ Text() string }

// maxTextDepth bounds the walk. A model cannot be self-referential by accident,
// but a pointer cycle would otherwise spin forever inside a save.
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

// ownText returns the value's own Text() if it has one, on the value or on its
// address (rich text and StreamField are used both ways, depending on whether
// the field is stored by value or behind a pointer).
func ownText(v reflect.Value) string {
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

// namedFields flattens a model into the two things a result needs: a heading
// and the text below it. The heading is the first Title or Name field, which is
// how every model in the framework spells one.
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
		// The heading is already in the collected text; a body that starts with
		// it would make every hit read like a title hit.
		if rest, ok := strings.CutPrefix(body, head); ok {
			body = rest
		}
		return head, strings.TrimSpace(body)
	}
	return "", strings.TrimSpace(body)
}

// titleField returns the value of the first Title or Name field, in that order:
// every framework model carries its heading in one of the two.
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

// isBookkeeping reports whether a field carries no searchable text: an id, a
// timestamp, a flag, a path, or an embedded framework struct whose own fields
// are already covered elsewhere. Facts and figures are left out on purpose —
// matching "42" or "true" is noise in a result list, and nothing searches for it
// except by accident.
func isBookkeeping(name string) bool {
	switch name {
	case "ID", "BaseID", "ObjectID", "IsSuperuser", "IsActive", "PasswordHash",
		"CreatedAt", "UpdatedAt", "DeletedAt", "LastLoginAt",
		"FirstPublishedAt", "LastPublishedAt", "LatestRevisionID",
		"SortOrder", "LockedBy", "LockedAt", "NumChild", "Depth",
		"Path", "URLPath", "Slug", "ContentType", "Live",
		"HasUnpublishedChanges", "NoIndex", "CanonicalURL",
		"OGImageID", "FocalPointX", "FocalPointY", "UploadedBy",
		"Width", "Height", "FileSize", "MimeType", "File",
		"ImageID", "DocumentID", "PageID", "Document", "Image", "BasePage", "SEOFields":
		return true
	}
	return false
}

var (
	// htmlTags matches one tag; elementContent matches a script or style
	// element whole, because their insides are not words anyone searches for.
	htmlTags       = regexp.MustCompile(`(?s)<[^>]*>`)
	elementContent = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)>`)
	spaceRuns      = regexp.MustCompile(`\s+`)
)

// cleanText collapses whitespace and turns HTML into the words it shows. The
// strip is deliberately crude: the index is a bag of words, so the only thing
// that matters is that every word a reader sees survives and none of the markup
// does.
//
// It runs on every string the walker collects, which is what keeps a rich text
// body from matching on "<p>" and a template path from matching on "html".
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
