package streamfield

import (
	"context"
	"html/template"
	"strings"
)

// RenderPublic renders all blocks sequentially.
func (s Schema[T]) RenderPublic(ctx context.Context) (template.HTML, error) {
	var sb strings.Builder
	for i := range s.Items {
		b, err := s.Items[i].Resolved()
		if err != nil {
			return "", err
		}
		html, err := b.RenderPublic(ctx)
		if err != nil {
			return "", err
		}
		sb.WriteString(string(html))
	}
	return template.HTML(sb.String()), nil
}

// Content renders the stream for public templates ({{.Body.Content}}); it
// uses a background context since plain block rendering needs no request state.
func (s Schema[T]) Content() template.HTML {
	out, _ := s.RenderPublic(context.Background())
	return out
}

// ---------------------------------------------------------------------------
// Context resolvers: blocks that reference other CMS objects (images,
// documents, snippets) resolve them through functions placed in the request
// context by the serving layer. This keeps Block implementations free of
// database dependencies.
// ---------------------------------------------------------------------------

type ctxKey int

const (
	mediaResolverKey ctxKey = iota
	documentResolverKey
	snippetRendererKey
	pageResolverKey
)

// MediaResolver resolves an image ID to a public rendition/original URL.
type MediaResolver func(ctx context.Context, imageID uint) (string, error)

// WithMediaResolver stores a media resolver in the context for RenderPublic.
func WithMediaResolver(ctx context.Context, r MediaResolver) context.Context {
	return context.WithValue(ctx, mediaResolverKey, r)
}

// DocumentResolver resolves a document ID to a public file URL.
type DocumentResolver func(ctx context.Context, documentID uint) (string, error)

// WithDocumentResolver stores a document resolver in the context.
func WithDocumentResolver(ctx context.Context, r DocumentResolver) context.Context {
	return context.WithValue(ctx, documentResolverKey, r)
}

// SnippetRenderer renders a snippet instance for public output.
type SnippetRenderer func(ctx context.Context, snippetType string, id uint) (template.HTML, error)

// WithSnippetRenderer stores a snippet renderer in the context.
func WithSnippetRenderer(ctx context.Context, r SnippetRenderer) context.Context {
	return context.WithValue(ctx, snippetRendererKey, r)
}

// PageResolver resolves a page ID to its public URL.
type PageResolver func(ctx context.Context, pageID uint) (string, error)

// WithPageResolver stores a page resolver in the context.
func WithPageResolver(ctx context.Context, r PageResolver) context.Context {
	return context.WithValue(ctx, pageResolverKey, r)
}

// MediaResolverFrom returns the media resolver stored in ctx, or nil.
func MediaResolverFrom(ctx context.Context) MediaResolver {
	r, _ := ctx.Value(mediaResolverKey).(MediaResolver)
	return r
}

// DocumentResolverFrom returns the document resolver stored in ctx, or nil.
func DocumentResolverFrom(ctx context.Context) DocumentResolver {
	r, _ := ctx.Value(documentResolverKey).(DocumentResolver)
	return r
}

// SnippetRendererFrom returns the snippet renderer stored in ctx, or nil.
func SnippetRendererFrom(ctx context.Context) SnippetRenderer {
	r, _ := ctx.Value(snippetRendererKey).(SnippetRenderer)
	return r
}

// PageResolverFrom returns the page resolver stored in ctx, or nil.
func PageResolverFrom(ctx context.Context) PageResolver {
	r, _ := ctx.Value(pageResolverKey).(PageResolver)
	return r
}
