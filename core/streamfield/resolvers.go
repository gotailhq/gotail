package streamfield

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"sync/atomic"

	"gotail.org/internal/plain"
)

// Rendition is an image as a page shows it, in its original size or as a copy.
type Rendition struct {
	URL    string `json:"url"`
	Alt    string `json:"alt"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Focus is where the focal point is, in the words of CSS: "63% 40%". It is empty when the
	// image has none.
	Focus string `json:"focus,omitempty"`
}

func (p Rendition) HTML() template.HTML {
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
	Media    func(ctx context.Context, imageID uint, filter string) (Rendition, error)
	Document func(ctx context.Context, documentID uint) (url, title string, err error)
	Snippet  func(ctx context.Context, snippetType string, id uint) (template.HTML, error)
	Page     func(ctx context.Context, pageID uint) (url, title string, err error)
	// PageInfo, DocumentType and ImageType let a constrained chooser check a reference.
	PageInfo func(ctx context.Context, pageID uint) (contentType string, live bool, err error)
	// Such a type is the extension of the file: ".pdf".
	DocumentType func(ctx context.Context, documentID uint) (ext string, err error)
	ImageType    func(ctx context.Context, imageID uint) (ext string, err error)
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
	r := Resolvers{}
	if plain.DB() != nil {
		for _, add := range withoutApp {
			add(&r)
		}
	}
	return r
}

var withoutApp []func(r *Resolvers)

// WithoutApp is for the packages of GoTail: what they add is there in a program that reads pages with GORM and has no gotail.New.
func WithoutApp(add func(r *Resolvers)) { withoutApp = append(withoutApp, add) }
