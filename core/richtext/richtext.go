// Package richtext provides a first-class rich text field type: editor-produced
// HTML stored as-is in a plain TEXT column and sanitized on render.
package richtext

import (
	"html/template"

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
