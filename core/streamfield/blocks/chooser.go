package blocks

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"strings"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

type PageChooserBlock struct {
	PageID uint `json:"page_id"`
}

func (b PageChooserBlock) Type() string      { return "page_chooser" }
func (b PageChooserBlock) ScalarKey() string { return "page_id" }

func (b PageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Link to a page", Icon: "link", Description: "A page of this site", Category: "Links"}
}

func (b PageChooserBlock) Validate() error { return nil }

func (b PageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.PageID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Page
	if resolver == nil {
		return "", errors.New("page chooser requires a page resolver in the render context")
	}
	href, title, err := resolver(ctx, b.PageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(title))), nil
}

// TemplateData is the page, of its own type, or nil when it is not online.
func (b PageChooserBlock) TemplateData(ctx context.Context) (any, error) {
	return livePage(ctx, b.PageID)
}

func (b PageChooserBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "page_chooser")
}

func (b PageChooserBlock) References(add adder) { add("page", b.PageID) }

type DocumentChooserBlock struct {
	DocumentID uint `json:"document_id"`
}

func (b DocumentChooserBlock) Type() string      { return "document_chooser" }
func (b DocumentChooserBlock) ScalarKey() string { return "document_id" }

func (b DocumentChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Document", Icon: "file", Description: "A file to download", Category: "Media"}
}

func (b DocumentChooserBlock) Validate() error { return nil }

func (b DocumentChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.DocumentID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Document
	if resolver == nil {
		return "", errors.New("document chooser requires a document resolver in the render context")
	}
	href, title, err := resolver(ctx, b.DocumentID)
	if err != nil {
		return "", err
	}
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Download document"
	}
	return template.HTML(fmt.Sprintf(`<a class="document-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(label))), nil
}

func (b DocumentChooserBlock) TemplateData(context.Context) (any, error) {
	return media.DocumentRef(b.DocumentID), nil
}

func (b DocumentChooserBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "document_chooser")
}

func (b DocumentChooserBlock) References(add adder) { add("document", b.DocumentID) }

type ImageChooserBlock struct {
	ImageID uint `json:"image_id"`
}

func (b ImageChooserBlock) Type() string      { return "image_chooser" }
func (b ImageChooserBlock) ScalarKey() string { return "image_id" }

func (b ImageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Image", Icon: "image", Description: "From the library, or a new one", Category: "Media"}
}

func (b ImageChooserBlock) Validate() error { return nil }

func (b ImageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.ImageID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Media
	if resolver == nil {
		return "", errors.New("image chooser requires a media resolver in the render context")
	}
	p, err := resolver(ctx, b.ImageID, "")
	if err != nil {
		return "", err
	}
	return p.HTML(), nil
}

func (b ImageChooserBlock) TemplateData(context.Context) (any, error) {
	return media.ImageRef(b.ImageID), nil
}

func (b ImageChooserBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "image_chooser")
	v.ImageTypes = formfield.Photos
	return v
}

func (b ImageChooserBlock) References(add adder) { add("image", b.ImageID) }

func livePage(ctx context.Context, id uint) (any, error) {
	if p, err := page.FindLive(ctx, id); p != nil || err != nil {
		return p, err
	}
	return nil, nil
}

// pageChooserInstance is a field for published pages of some types.
type pageChooserInstance struct {
	PageChooserBlock
	typeID string
	types  []string // content types, empty for any page
}

func (p *pageChooserInstance) Type() string { return p.typeID }

func (p *pageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(p, "page_chooser")
	v.PageTypes = p.types
	return v
}

// documentChooserInstance is a field for documents with some file extensions, or any.
type documentChooserInstance struct {
	DocumentChooserBlock
	typeID     string
	extensions []string
}

func (d *documentChooserInstance) Type() string { return d.typeID }

func (d *documentChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(d, "document_chooser")
	v.DocumentTypes = d.extensions
	return v
}

// imageChooserInstance is a field for images of some formats, or of any but an SVG.
type imageChooserInstance struct {
	ImageChooserBlock
	typeID  string
	formats []string
}

func (i *imageChooserInstance) Type() string { return i.typeID }

func (i *imageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(i, "image_chooser")
	if v.ImageTypes = i.formats; len(i.formats) == 0 {
		v.ImageTypes = formfield.Photos
	}
	return v
}

// snippetRefInstance is a field for one snippet.
type snippetRefInstance struct {
	TypeID      string `json:"-"`
	Table       string `json:"-"`
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
}

func (c *snippetRefInstance) Type() string { return c.TypeID }

func (c *snippetRefInstance) Validate() error {
	if c.SnippetID != 0 && c.SnippetType != c.Table {
		return fmt.Errorf("the snippet has to be one of “%s”", c.Table)
	}
	return nil
}

func (c *snippetRefInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "snippet_chooser")
	v.SnippetTypes = []string{c.Table}
	return v
}

type adder = func(kind string, id uint)
