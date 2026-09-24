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
	// The resolvers a constrained chooser needs to check a stored reference:
	// each reports what the target *is*, where the resolvers above only
	// produce its address.
	pageInfoResolverKey
	documentTypeResolverKey
	imageTypeResolverKey
)

// DefaultResolvers holds resolvers used as a fallback when the rendering
// context carries none. Template rendering ({{.Body.Content}}) cannot receive
// a request context, so the serving layer installs process-wide defaults at
// startup; blocks keep their database-free design because resolution still
// happens through plain functions.
//
// The first four produce output. The last three answer questions about a
// reference — what type the target is — and are needed only by chooser blocks
// that declare constraints (see Constraints); an application that sets none of
// them still renders unconstrained choosers exactly as before.
type DefaultResolvers struct {
	Media    MediaResolver
	Document DocumentResolver
	Snippet  SnippetRenderer
	Page     PageResolver
	// PageInfo, DocumentType and ImageType let a constrained chooser verify a
	// stored reference before emitting it.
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

// MediaResolver resolves an image ID to its public rendition/original URL and
// the alt text stored on the media record.
type MediaResolver func(ctx context.Context, imageID uint) (url string, altText string, err error)

// WithMediaResolver stores a media resolver in the context for RenderPublic.
func WithMediaResolver(ctx context.Context, r MediaResolver) context.Context {
	return context.WithValue(ctx, mediaResolverKey, r)
}

// DocumentResolver resolves a document ID to its public file URL and the
// title stored on the record; the title is used as the download link text.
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

// MediaResolverFrom returns the media resolver stored in ctx, falling back to
// the process-wide default when none is present.
func MediaResolverFrom(ctx context.Context) MediaResolver {
	if r, ok := ctx.Value(mediaResolverKey).(MediaResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Media
	}
	return nil
}

// DocumentResolverFrom returns the document resolver stored in ctx, falling
// back to the process-wide default when none is present.
func DocumentResolverFrom(ctx context.Context) DocumentResolver {
	if r, ok := ctx.Value(documentResolverKey).(DocumentResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Document
	}
	return nil
}

// SnippetRendererFrom returns the snippet renderer stored in ctx, falling
// back to the process-wide default when none is present.
func SnippetRendererFrom(ctx context.Context) SnippetRenderer {
	if r, ok := ctx.Value(snippetRendererKey).(SnippetRenderer); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Snippet
	}
	return nil
}

// PageResolverFrom returns the page resolver stored in ctx, falling back to
// the process-wide default when none is present.
func PageResolverFrom(ctx context.Context) PageResolver {
	if r, ok := ctx.Value(pageResolverKey).(PageResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.Page
	}
	return nil
}
