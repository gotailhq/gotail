package streamfield

import (
	"context"
	"html/template"
	"strings"
	"sync/atomic"
)

// RenderPublic renders all blocks sequentially.
func (s Schema[T]) RenderPublic(ctx context.Context) (template.HTML, error) {
	var sb strings.Builder
	for i := range s.Items {
		b, err := s.resolveItem(s.Items[i])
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

// Content renders the stream for templates ({{.Body.Content}}). If one block fails to
// render, the result is empty.
func (s Schema[T]) Content() template.HTML {
	out, _ := s.RenderPublic(context.Background())
	return out
}

type ctxKey int

const (
	mediaResolverKey ctxKey = iota
	documentResolverKey
	snippetRendererKey
	pageResolverKey
	pageInfoResolverKey
	documentTypeResolverKey
	imageTypeResolverKey
)

// DefaultResolvers are used when the rendering context carries no resolver, as for
// {{.Body.Content}}, which cannot receive a request context.
type DefaultResolvers struct {
	Media    MediaResolver
	Document DocumentResolver
	Snippet  SnippetRenderer
	Page     PageResolver
	// PageInfo, DocumentType and ImageType let a constrained chooser check a reference.
	PageInfo     PageInfoResolver
	DocumentType DocumentTypeResolver
	ImageType    ImageTypeResolver
}

var defaultResolvers atomic.Pointer[DefaultResolvers]

// SetDefaultResolvers installs the process-wide fallback resolvers.
func SetDefaultResolvers(d DefaultResolvers) { defaultResolvers.Store(&d) }

// ResetDefaultResolvers clears the fallbacks (intended for tests).
func ResetDefaultResolvers() { defaultResolvers.Store(nil) }

func defaultResolversNow() *DefaultResolvers { return defaultResolvers.Load() }

// MediaResolver resolves an image ID to its public URL and alt text.
type MediaResolver func(ctx context.Context, imageID uint) (url string, altText string, err error)

// WithMediaResolver stores a media resolver in the context for RenderPublic.
func WithMediaResolver(ctx context.Context, r MediaResolver) context.Context {
	return context.WithValue(ctx, mediaResolverKey, r)
}

// DocumentResolver resolves a document ID to its public URL and title.
type DocumentResolver func(ctx context.Context, documentID uint) (url string, title string, err error)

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

// MediaResolverFrom returns the media resolver for ctx, or the default.
func MediaResolverFrom(ctx context.Context) MediaResolver {
	if r, ok := ctx.Value(mediaResolverKey).(MediaResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Media
	}
	return nil
}

// DocumentResolverFrom returns the document resolver for ctx, or the default.
func DocumentResolverFrom(ctx context.Context) DocumentResolver {
	if r, ok := ctx.Value(documentResolverKey).(DocumentResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Document
	}
	return nil
}

// SnippetRendererFrom returns the snippet renderer for ctx, or the default.
func SnippetRendererFrom(ctx context.Context) SnippetRenderer {
	if r, ok := ctx.Value(snippetRendererKey).(SnippetRenderer); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Snippet
	}
	return nil
}

// PageResolverFrom returns the page resolver for ctx, or the default.
func PageResolverFrom(ctx context.Context) PageResolver {
	if r, ok := ctx.Value(pageResolverKey).(PageResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Page
	}
	return nil
}
