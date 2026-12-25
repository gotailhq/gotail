// Package richtext is the rich text field: formatted text, as the editor in the admin stores it.
package richtext

import (
	"context"
	"html/template"
	"strings"
	"sync/atomic"

	"golang.org/x/net/html"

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
	return Resolve(ctx, Sanitize(stored)), nil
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
	// Without resolvers: the words do not depend on where a link leads.
	shown, err := HTML(streamfield.WithResolvers(context.Background(), streamfield.Resolvers{}), stored)
	if err != nil {
		return ""
	}
	var b strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(string(shown)))
	for tokens.Next() != html.ErrorToken {
		if tok := tokens.Token(); tok.Type == html.TextToken {
			b.WriteString(tok.Data)
		} else if !inline[tok.Data] {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var inline = map[string]bool{"a": true, "b": true, "code": true, "em": true, "i": true, "s": true, "strong": true, "sub": true, "sup": true, "u": true}
