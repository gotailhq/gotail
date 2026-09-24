// Package richtext provides a first-class rich text field type: editor-produced
// HTML stored as-is in a plain TEXT column and sanitized on render.
package richtext

import (
	"html/template"
	"strings"

	"github.com/microcosm-cc/bluemonday"
)

// RichText is HTML produced by the admin rich text editor. It behaves like a
// string everywhere (storage, forms, diffs); rendering goes through Sanitize.
type RichText string

// Policy is the shared bluemonday policy for editor-produced rich text:
// standard formatting elements plus links and media, with only http/https
// link schemes allowed. The rich_text stream block renders with the same
// rules, so field content and block content sanitize identically.
var Policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "strong", "em", "u", "s", "a", "ul", "ol", "li",
		"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"b", "i", // produced by contenteditable bold/italic commands
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th", "td")
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("src", "alt", "width", "height").OnElements("img")
	// Strip unsafe link schemes (javascript:, data:, ...).
	p.AllowURLSchemes("http", "https")
	return p
}()

// Sanitize returns the HTML with everything outside Policy stripped.
func Sanitize(html string) string { return Policy.Sanitize(html) }

// HTML returns sanitized HTML safe for template rendering.
func (r RichText) HTML() template.HTML { return template.HTML(Sanitize(string(r))) }

// Text returns the words the HTML shows, with the markup removed. It is what
// search indexing stores: matching a stored body on "<p>" or a class name would
// turn markup into a search hit. Sanitizing first is not needed — the tags are
// dropped either way — but the entity handling is the same as the renderer's,
// so "&amp;" and "&" match each other.
func (r RichText) Text() string { return stripTags(Sanitize(string(r))) }

// stripTags removes tags and decodes the entities that survive sanitizing.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
			b.WriteRune(' ')
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = strings.ReplaceAll(out, "&nbsp;", " ")
	out = strings.ReplaceAll(out, "&amp;", "&")
	out = strings.ReplaceAll(out, "&lt;", "<")
	out = strings.ReplaceAll(out, "&gt;", ">")
	out = strings.ReplaceAll(out, "&#39;", "'")
	out = strings.ReplaceAll(out, "&quot;", `"`)
	return strings.Join(strings.Fields(out), " ")
}
