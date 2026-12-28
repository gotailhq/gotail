package blocks

import (
	"context"
	"html/template"

	"github.com/microcosm-cc/bluemonday"

	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
)

// RichTextBlock is a richtext.RichText as a block.
type RichTextBlock struct {
	HTML string `json:"html"`
}

func (b RichTextBlock) Type() string      { return "rich_text" }
func (b RichTextBlock) ScalarKey() string { return "html" }

func (b RichTextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Text", Icon: "type", Description: "With headings, links and pictures", Category: "Text"}
}

func (b RichTextBlock) Validate() error { return nil }

func (b RichTextBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	return richtext.HTML(ctx, b.HTML)
}

func (b RichTextBlock) TemplateData(ctx context.Context) (any, error) { return b.RenderPublic(ctx) }

func (b RichTextBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "rich_text")
	v.Words = richtext.Words
	return v
}

func (b RichTextBlock) References(add adder) { richtext.References(b.HTML, add) }

type richTextInstance struct {
	RichTextBlock
	typeID string
	offers richtext.Features
}

func (r *richTextInstance) Type() string { return r.typeID }

func (r *richTextInstance) Meta() streamfield.BlockMeta {
	m := r.RichTextBlock.Meta()
	m.Label, m.Description = humanize(r.typeID), "Formatted text"
	return m
}

func (r *richTextInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(r, "rich_text")
	v.Words, v.Features = richtext.Words, r.offers
	return v
}

// RegisterRichTextBlock registers a rich text block for richtext.Only or richtext.Without some features.
func RegisterRichTextBlock(typeID string, offers richtext.Features) streamfield.Block {
	return streamfield.RegisterBlock(&richTextInstance{typeID: typeID, offers: offers})
}

// RawHTMLBlock stores author HTML, which is sanitized on render.
type RawHTMLBlock struct {
	HTML string `json:"html"`
}

func (b RawHTMLBlock) Type() string      { return "raw_html" }
func (b RawHTMLBlock) ScalarKey() string { return "html" }

func (b RawHTMLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "HTML", Icon: "code-2", Description: "Code that you write yourself", Category: "Advanced"}
}

func (b RawHTMLBlock) Validate() error { return nil }

func (b RawHTMLBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	return richtext.Resolve(ctx, rawHTMLPolicy.Sanitize(b.HTML)), nil
}

func (b RawHTMLBlock) TemplateData(ctx context.Context) (any, error) { return b.RenderPublic(ctx) }

func (b RawHTMLBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "raw_html")
	v.Words = func(stored string) string { return streamfield.MarkupWords(rawHTMLPolicy.Sanitize(stored)) }
	return v
}

var rawHTMLPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	// Whatever is not listed is stripped. Never allow scripts or event handlers.
	p.AllowElements("div", "span", "p", "br", "strong", "em", "a", "ul", "ol",
		"li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th",
		"td", "hr", "section", "article", "header", "footer", "nav", "main", "aside")
	p.AllowAttrs("href", "title", "class", "id").OnElements("a", "div", "span",
		"section", "article", "header", "footer", "nav", "main", "aside", "p",
		"table", "img")
	p.AllowAttrs("src", "alt", "width", "height", "class").OnElements("img")
	richtext.AllowURLs(p)
	return p
}()
