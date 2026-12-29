package blocks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
	"gotail.org/internal/logs"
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

// RegisterPageChooser registers a page chooser that accepts only published pages of
// the given types. With no types it accepts any page, drafts included.
//
//	blocks.RegisterPageChooser("related_story", &models.Story{})
//
// Editors see "Related story". This one and the choosers for documents and images need a name for
// each set of what they accept, because a stored block holds only its type and an id. A stored
// reference that is no longer allowed renders nothing and is logged.
func RegisterPageChooser(typeID string, protos ...page.PageInterface) streamfield.Block {
	var types []string
	for _, proto := range protos {
		if proto == nil {
			panic("blocks: RegisterPageChooser(" + typeID + ") got a nil page prototype")
		}
		types = append(types, proto.ContentType())
	}
	return streamfield.RegisterBlock(&pageChooserInstance{typeID: typeID, types: types})
}

// pageChooserInstance is a PageChooserBlock for published pages of some types.
type pageChooserInstance struct {
	PageChooserBlock
	typeID string
	types  []string // content types, empty for any page
}

func (p *pageChooserInstance) Type() string { return p.typeID }

func (p *pageChooserInstance) Meta() streamfield.BlockMeta {
	types := make([]string, len(p.types))
	for i, contentType := range p.types {
		types[i] = page.TypeLabel(contentType)
	}
	return own(p.PageChooserBlock, p.typeID, "A page of the type ", types)
}

func (p *pageChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if ok, err := p.accepts(ctx); !ok {
		return "", err
	}
	return p.PageChooserBlock.RenderPublic(ctx)
}

// accepts reports whether the page may be shown: it may have been taken offline since.
func (p *pageChooserInstance) accepts(ctx context.Context) (bool, error) {
	info := streamfield.ResolversFrom(ctx).PageInfo
	if p.PageID == 0 || len(p.types) == 0 || info == nil {
		return true, nil
	}
	contentType, live, err := info(ctx, p.PageID)
	switch {
	case err != nil:
		return false, err
	case !live: // nobody's mistake
		return false, nil
	case !slices.Contains(p.types, contentType):
		return refuse(ctx, p.typeID, "page #%d of type %q, which it does not allow (%s)", p.PageID, contentType, strings.Join(p.types, ", "))
	}
	return true, nil
}

func (p *pageChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if ok, err := p.accepts(ctx); !ok {
		return nil, err
	}
	return livePage(ctx, p.PageID)
}

func (p *pageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(p, "page_chooser")
	v.PageTypes = p.types
	v.LiveOnly = len(p.types) > 0
	return v
}

// RegisterDocumentChooser registers a document chooser restricted to the given
// extensions, such as "pdf". With no extensions it accepts any document.
func RegisterDocumentChooser(typeID string, extensions ...string) streamfield.Block {
	return streamfield.RegisterBlock(&documentChooserInstance{typeID: typeID, extensions: normalizeList(typeID, extensions)})
}

// documentChooserInstance is a DocumentChooserBlock for some file extensions.
type documentChooserInstance struct {
	DocumentChooserBlock
	typeID     string
	extensions []string
}

func (d *documentChooserInstance) Type() string { return d.typeID }

func (d *documentChooserInstance) Meta() streamfield.BlockMeta {
	return own(d.DocumentChooserBlock, d.typeID, "Only ", upper(d.extensions))
}

func (d *documentChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if ok, err := d.accepts(ctx); !ok {
		return "", err
	}
	return d.DocumentChooserBlock.RenderPublic(ctx)
}

func (d *documentChooserInstance) accepts(ctx context.Context) (bool, error) {
	return acceptsFile(ctx, d.typeID, "document", d.DocumentID, d.extensions, streamfield.ResolversFrom(ctx).DocumentType)
}

func (d *documentChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if ok, err := d.accepts(ctx); !ok {
		return media.DocumentRef(0), err
	}
	return media.DocumentRef(d.DocumentID), nil
}

func (d *documentChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(d, "document_chooser")
	v.DocumentTypes = d.extensions
	return v
}

// RegisterImageChooser registers an image chooser restricted to the given formats,
// such as "jpeg". With no formats it accepts any image but an SVG.
func RegisterImageChooser(typeID string, formats ...string) streamfield.Block {
	return streamfield.RegisterBlock(&imageChooserInstance{typeID: typeID, formats: normalizeList(typeID, formats)})
}

// imageChooserInstance is an ImageChooserBlock for some image formats.
type imageChooserInstance struct {
	ImageChooserBlock
	typeID  string
	formats []string
}

func (i *imageChooserInstance) Type() string { return i.typeID }

func (i *imageChooserInstance) Meta() streamfield.BlockMeta {
	return own(i.ImageChooserBlock, i.typeID, "Only ", upper(i.formats))
}

func (i *imageChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if ok, err := i.accepts(ctx); !ok {
		return "", err
	}
	return i.ImageChooserBlock.RenderPublic(ctx)
}

func (i *imageChooserInstance) accepts(ctx context.Context) (bool, error) {
	return acceptsFile(ctx, i.typeID, "image", i.ImageID, i.formats, streamfield.ResolversFrom(ctx).ImageType)
}

func (i *imageChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if ok, err := i.accepts(ctx); !ok {
		return media.ImageRef(0), err
	}
	return media.ImageRef(i.ImageID), nil
}

func (i *imageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(i, "image_chooser")
	if v.ImageTypes = i.formats; len(i.formats) == 0 {
		v.ImageTypes = formfield.Photos
	}
	return v
}

func acceptsFile(ctx context.Context, typeID, what string, id uint, allowed []string, extOf func(context.Context, uint) (string, error)) (bool, error) {
	if id == 0 || len(allowed) == 0 || extOf == nil {
		return true, nil
	}
	ext, err := extOf(ctx, id)
	if err != nil {
		return false, err
	}
	if !slices.Contains(allowed, streamfield.CanonicalExt(ext)) {
		return refuse(ctx, typeID, "%s #%d (%s), which it does not allow (%s)", what, id, ext, strings.Join(allowed, ", "))
	}
	return true, nil
}

// refuse logs why nothing is shown. It is no error: one stale reference does not fail the page.
func refuse(ctx context.Context, typeID, reason string, args ...any) (bool, error) {
	logs.For(ctx).Error("gotail: streamfield: nothing rendered", "block", typeID, "reason", fmt.Sprintf(reason, args...))
	return false, nil
}

// extension is what an upload can have as its own. Any other is stored as .bin.
var extension = regexp.MustCompile(`^[a-z0-9]{1,9}$`)

// normalizeList returns the extensions in canonical spelling, without empty ones. It takes "image/png"
// for "png".
func normalizeList(typeID string, in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		ext := streamfield.CanonicalExt(strings.TrimPrefix(strings.TrimSpace(s), "image/"))
		if ext == "" {
			continue
		}
		if !extension.MatchString(ext) {
			panic(fmt.Sprintf("blocks: chooser %q: %q is no extension such as \"pdf\"", typeID, s))
		}
		out = append(out, ext)
	}
	return out
}

// own is the wording of a chooser with a name of the project, and says what it accepts: "Price list" and "Only
// PDF" for "price_list". One that is called "image_chooser.png" is "Image (PNG)".
func own(chooser streamfield.Block, typeID, says string, accepts []string) streamfield.BlockMeta {
	m := chooser.Meta()
	only := strings.Join(accepts, ", ")
	if last := len(accepts) - 1; last > 0 {
		only = strings.Join(accepts[:last], ", ") + " or " + accepts[last]
	}
	if !strings.HasPrefix(typeID, chooser.Type()+".") {
		m.Label = humanize(typeID)
	} else if only != "" {
		m.Label += " (" + only + ")"
	}
	if only != "" {
		m.Description = says + only
	}
	return m
}

func upper(extensions []string) []string {
	out := make([]string, len(extensions))
	for i, ext := range extensions {
		out[i] = strings.ToUpper(ext)
	}
	return out
}

// RegisterSnippetChooser registers a reference to one snippet of proto's type. The
// type ID is saved with the content, so renaming it orphans existing blocks.
func RegisterSnippetChooser(typeID string, proto snippet.SnippetInterface) streamfield.Block {
	table := proto.TableName()
	return streamfield.RegisterBlock(&snippetRefInstance{TypeID: typeID, Table: table, from: cmp.Or(proto.DisplayName(), table)})
}

// snippetRefInstance references one snippet of a type fixed at registration.
type snippetRefInstance struct {
	TypeID      string `json:"-"`
	Table       string `json:"-"`
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
	from        string // "Authors"
}

func (c *snippetRefInstance) Type() string { return c.TypeID }

func (c *snippetRefInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "boxes", Description: "From “" + c.from + "”"}
}

func (c *snippetRefInstance) Validate() error {
	if c.SnippetID != 0 && c.SnippetType != c.Table {
		return fmt.Errorf("the snippet has to be one of “%s”", c.Table)
	}
	return nil
}

func (c *snippetRefInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if c.SnippetID == 0 {
		return "", nil
	}
	renderer := streamfield.ResolversFrom(ctx).Snippet
	if renderer == nil {
		return "", errors.New("snippet ref requires a snippet renderer in the render context")
	}
	// Render from the table the block was registered with, as TemplateData and References
	// do; a stored snippet_type does not get to choose another registered snippet kind.
	return renderer(ctx, c.Table, c.SnippetID)
}

func (c *snippetRefInstance) TemplateData(ctx context.Context) (any, error) {
	if c.SnippetID == 0 {
		return nil, nil
	}
	row, err := snippet.Find(ctx, c.Table, c.SnippetID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return row, err
}

func (c *snippetRefInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "snippet_chooser")
	v.SnippetTypes = []string{c.Table}
	return v
}

func (c *snippetRefInstance) References(add adder) { add(c.Table, c.SnippetID) }

type adder = func(kind string, id uint)
