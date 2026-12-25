package streamfield

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"reflect"
	"strings"
	"sync/atomic"

	"gotail.org/internal/together"
)

// RenderPublic renders the blocks in order. It leaves out those that fail and returns why.
func (s Schema[T]) RenderPublic(ctx context.Context) (template.HTML, error) {
	return RenderItems(ctx, s.Items, s.resolveItem)
}

// RenderItems is RenderPublic for the items of any block that holds others.
func RenderItems(ctx context.Context, items []TypedBlock, decode func(TypedBlock) (Block, error)) (template.HTML, error) {
	var sb strings.Builder
	var failed []error
	fail := func(i int, err error) { failed = append(failed, fmt.Errorf("item %d (%s): %w", i, items[i].Type, err)) }
	blocks := make([]Block, len(items))
	for i, item := range items {
		b, err := decode(item)
		if err != nil {
			fail(i, err)
			continue
		}
		blocks[i] = b
	}
	ctx = together.Announce(ctx, ResolversFrom(ctx).Announce, func(add func(kind string, id uint)) {
		for _, b := range blocks {
			if r, ok := b.(ReferringBlock); ok {
				r.References(add)
			}
		}
	})
	for i, b := range blocks {
		if b == nil {
			continue
		}
		out, err := Render(ctx, b)
		sb.WriteString(string(out))
		if err != nil {
			fail(i, err)
		}
	}
	return template.HTML(sb.String()), errors.Join(failed...)
}

// ReferringBlock is a block that shows stored records. The kind is "image", "document", "page" or the
// table of a snippet. The records of all blocks on a page are then read together, and not one by one.
type ReferringBlock interface {
	References(add func(kind string, id uint))
}

// Render is the HTML of a block: from the project's template for its type, or else its own.
func Render(ctx context.Context, b Block) (template.HTML, error) {
	if own := ResolversFrom(ctx).Block; own != nil {
		if out, found, err := own(ctx, b); found {
			return out, err
		}
	}
	return b.RenderPublic(ctx)
}

// Data is {{.}} in that template: the block, or what a method of it returns.
func Data(ctx context.Context, b Block) (any, error) {
	if own := ResolversFrom(ctx).Context; own != nil {
		if data, found, err := own(ctx, b); found {
			return data, err
		}
	}
	if d, ok := b.(interface {
		TemplateData(ctx context.Context) (any, error)
	}); ok {
		return d.TemplateData(ctx)
	}
	return b, nil
}

// In sets the context that HTML gives to the blocks. HTML is empty once that is done.
func (s *Schema[T]) In(ctx context.Context) { s.ctx = ctx }

// Bind does so for every StreamField in v, a pointer to a struct.
func Bind(ctx context.Context, v any) { bind(together.NewContent(ctx), reflect.ValueOf(v).Elem()) }

func bind(ctx context.Context, v reflect.Value) {
	for i := range v.NumField() {
		if f := v.Type().Field(i); !f.IsExported() {
			continue
		} else if s, ok := v.Field(i).Addr().Interface().(interface{ In(context.Context) }); ok {
			s.In(ctx)
		} else if f.Anonymous && f.Type.Kind() == reflect.Struct {
			bind(ctx, v.Field(i))
		}
	}
}

// HTML is RenderPublic for templates: {{.Body.HTML}}. It logs the blocks that fail.
func (s Schema[T]) HTML() (out template.HTML) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	err := context.Cause(ctx)
	if err == nil {
		out, err = s.RenderPublic(ctx)
	}
	if err != nil {
		slog.Error("gotail: streamfield: blocks left out", "error", err)
	}
	return out
}

// Picture is an image as a page shows it, in its original size or as a copy.
type Picture struct {
	URL, Alt      string
	Width, Height int
	// Focus is where the focal point is, in the words of CSS: "63% 40%". It is empty when the
	// image has none.
	Focus string
}

func (p Picture) HTML() template.HTML {
	more := ""
	if p.Width > 0 && p.Height > 0 {
		more = fmt.Sprintf(` width="%d" height="%d"`, p.Width, p.Height)
	}
	if p.Focus != "" {
		// For a style sheet that crops: object-position: var(--focal-point). Set right here, it
		// would also move a picture that fits into its box.
		more += fmt.Sprintf(` style="--focal-point: %s"`, html.EscapeString(p.Focus))
	}
	return template.HTML(fmt.Sprintf(`<img src="%s" alt="%s"%s>`, html.EscapeString(p.URL), html.EscapeString(p.Alt), more))
}

// Resolvers turn the ids in blocks into addresses, texts and HTML. Each may be nil.
type Resolvers struct {
	Media    func(ctx context.Context, imageID uint, filter string) (Picture, error)
	Document func(ctx context.Context, documentID uint) (url, title string, err error)
	Snippet  func(ctx context.Context, snippetType string, id uint) (template.HTML, error)
	Page     func(ctx context.Context, pageID uint) (url, title string, err error)
	// PageInfo, DocumentType and ImageType let a constrained chooser check a reference.
	PageInfo     func(ctx context.Context, pageID uint) (contentType string, live bool, err error)
	DocumentType func(ctx context.Context, documentID uint) (mimeType string, err error)
	ImageType    func(ctx context.Context, imageID uint) (mimeType string, err error)
	Block        func(ctx context.Context, b Block) (html template.HTML, found bool, err error)
	Context      func(ctx context.Context, b Block) (data any, found bool, err error)
	// Announce gets the records that the others are going to be asked for, see ReferringBlock.
	Announce func(kind string, ids []uint)
}

var defaultResolvers atomic.Pointer[Resolvers]

// SetDefaultResolvers installs the process-wide resolvers, for all that a template prints.
func SetDefaultResolvers(r Resolvers) { defaultResolvers.Store(&r) }

type resolversKey struct{}

// WithResolvers replaces the resolvers for what is rendered with ctx.
func WithResolvers(ctx context.Context, r Resolvers) context.Context {
	return context.WithValue(ctx, resolversKey{}, r)
}

// ResolversFrom returns the resolvers of ctx, or else the process-wide ones.
func ResolversFrom(ctx context.Context) Resolvers {
	if r, ok := ctx.Value(resolversKey{}).(Resolvers); ok {
		return r
	}
	if r := defaultResolvers.Load(); r != nil {
		return *r
	}
	return Resolvers{}
}
