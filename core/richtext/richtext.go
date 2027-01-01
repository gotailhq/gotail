// Package richtext is the rich text field: formatted text, as the editor in the admin stores it.
package richtext

import (
	"context"
	"html/template"
	"regexp"
	"strings"
	"sync/atomic"

	"gotail.org/core/streamfield"
	"gotail.org/internal/logs"
)

// RichText is what the editor in the admin has stored.
type RichText string

// HTML returns what a template prints. A text that has no HTML is logged and left out.
func (r RichText) HTML() template.HTML {
	out, err := HTML(context.Background(), string(r))
	if err != nil {
		logs.Default().Error("gotail: a rich text cannot be shown", "error", err)
	}
	return out
}

// Text returns the words that are shown, for the search index.
func (r RichText) Text() string { return Words(string(r)) }

// Backend is a rich text editor, with what the site shows for a text that it has stored.
type Backend interface {
	// HTML has to return safe HTML: nothing checks it afterwards.
	HTML(ctx context.Context, stored string) (template.HTML, error)
	// Editor returns a script that calls gotailAdmin.registerRichTextEditor, and its style
	// sheet. Without a script the admin keeps its own editor.
	Editor() (script, style []byte)
}

// TiptapBackend is the built-in editor. It stores HTML that may refer to pages, documents
// and images by id (see Resolve).
type TiptapBackend struct{}

func (TiptapBackend) Editor() (script, style []byte) { return nil, nil }

func (TiptapBackend) HTML(ctx context.Context, stored string) (template.HTML, error) {
	return Resolve(ctx, Sanitize(paragraphs(stored))), nil
}

var (
	tag       = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9]*[\s/>]`)
	ampersand = regexp.MustCompile(`&(#?\w+;)?`)
	emptyLine = regexp.MustCompile(`\n[\s\p{Zs}]*\n`)
)

// paragraphs makes HTML of a plain text, which is in the field when it was a text field before.
// read in frontend/src/tiptap/html.ts does the same for the editor.
func paragraphs(text string) string {
	if tag.MatchString(text) {
		return text
	}
	text = strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n")
	if text == "" {
		return ""
	}
	text = ampersand.ReplaceAllStringFunc(text, func(found string) string {
		if found == "&" { // or a browser reads &region= in an address as ®ion=
			return "&amp;"
		}
		return found
	})
	text = emptyLine.ReplaceAllString(strings.ReplaceAll(text, "<", "&lt;"), "</p><p>")
	return "<p>" + strings.ReplaceAll(text, "\n", "<br>") + "</p>"
}

type backendHolder struct{ Backend }

var defaultBackend atomic.Value // backendHolder

// UseDefaultBackend sets the backend for the whole process; nil restores TiptapBackend.
func UseDefaultBackend(b Backend) {
	if b == nil {
		b = TiptapBackend{}
	}
	defaultBackend.Store(backendHolder{b})
}

func init() { UseDefaultBackend(nil) }

// HTML turns a stored text into what the site shows.
func HTML(ctx context.Context, stored string) (template.HTML, error) {
	if stored == "" {
		return "", nil
	}
	return defaultBackend.Load().(backendHolder).HTML(ctx, stored)
}

// Words returns the words of a stored text, for the search index.
func Words(stored string) string {
	if _, ok := defaultBackend.Load().(backendHolder).Backend.(TiptapBackend); ok { // what HTML takes out has no words
		return streamfield.MarkupWords(paragraphs(stored))
	}
	// Without resolvers: the words do not depend on where a link leads.
	shown, err := HTML(streamfield.WithResolvers(context.Background(), streamfield.Resolvers{}), stored)
	if err != nil {
		return ""
	}
	return streamfield.MarkupWords(string(shown))
}
