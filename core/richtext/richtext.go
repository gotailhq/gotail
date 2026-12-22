// Package richtext provides a first-class rich text field type: editor-produced
// HTML stored as-is in a plain TEXT column and sanitized on render.
package richtext

import (
	"html/template"
	"strings"

	"github.com/microcosm-cc/bluemonday"
)

// RichText is HTML produced by the admin rich text editor. HTML() sanitizes it.
type RichText string

// Policy is the sanitizing policy of RichText fields and the rich_text stream block.
var Policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "strong", "em", "u", "s", "a", "ul", "ol", "li",
		"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"b", "i", "div", "hr", "sub", "sup", // made by the editor or pasted into it
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th", "td")
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("src", "alt", "width", "height").OnElements("img")
	AllowURLs(p)
	return p
}()

// AllowURLs lets p keep web, mail, phone and relative links. It refuses javascript: and data:.
func AllowURLs(p *bluemonday.Policy) {
	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowRelativeURLs(true)
}

// Sanitize returns the HTML with everything outside Policy stripped.
func Sanitize(html string) string { return Policy.Sanitize(html) }

// HTML returns sanitized HTML safe for template rendering.
func (r RichText) HTML() template.HTML { return template.HTML(Sanitize(string(r))) }

// Text returns the words the HTML shows, for search indexing. Sanitizing drops the
// contents of script and style elements.
func (r RichText) Text() string { return stripTags(Sanitize(string(r))) }

// stripTags removes tags and decodes common entities.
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
