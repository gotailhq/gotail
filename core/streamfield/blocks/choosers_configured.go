package blocks

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/streamfield"
)

// Configured choosers accept only certain pages, documents or images. Each set of
// allowed targets needs a name of its own, because a stored block holds only its type
// and the target's id:
//
//	blocks.RegisterPageChooser("page_chooser.product", &models.ProductPage{})
//	blocks.RegisterPageChooser("page_chooser.shop",
//		&models.ProductPage{}, &models.VariantPage{})
//
// The admin's picker filters by the constraint. A stored reference that is no longer
// allowed renders nothing and is logged.

// pageChooserInstance is a registered page chooser. Its configuration is unexported,
// so json.Unmarshal cannot overwrite it from a stored payload.
type pageChooserInstance struct {
	PageID uint `json:"page_id"`

	typeID  string
	allowed streamfield.Constraints
	shownAs string // allowed types, for the block picker's wording
}

func (p *pageChooserInstance) Type() string                         { return p.typeID }
func (p *pageChooserInstance) ScalarKey() string                    { return "page_id" }
func (p *pageChooserInstance) Constraints() streamfield.Constraints { return p.allowed }
func (p *pageChooserInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{
		Label:       chooserLabel("Page Chooser", p.shownAs),
		Icon:        "link",
		Description: chooserDescription("Link to a page", p.shownAs),
		Category:    "Chooser",
	}
}

// Validate checks nothing, because it has no database to look the page up in. The
// picker and the render path enforce the constraint.
func (p *pageChooserInstance) Validate() error { return nil }

func (p *pageChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if p.PageID == 0 {
		return "", nil
	}
	if err := p.check(ctx); err != nil {
		return "", refusal(err)
	}
	resolver := streamfield.ResolversFrom(ctx).Page
	if resolver == nil {
		return "", errors.New("page chooser requires a page resolver in the render context")
	}
	href, err := resolver(ctx, p.PageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">View page</a>`, html.EscapeString(href))), nil
}

// check verifies the reference against the allowed types and the publish rule. It
// allows everything if the application installed no resolver.
func (p *pageChooserInstance) check(ctx context.Context) error {
	info := streamfield.ResolversFrom(ctx).PageInfo
	if info == nil {
		return nil
	}
	contentType, live, err := info(ctx, p.PageID)
	if err != nil {
		return err
	}
	if p.allowed.LiveOnly && !live {
		logRefusal(p.typeID, fmt.Sprintf("page #%d, which is not published", p.PageID))
		return errRefused
	}
	if !p.allowed.AllowsPageType(contentType) {
		logRefusal(p.typeID, fmt.Sprintf("page #%d of type %q, which it does not allow (%s)",
			p.PageID, contentType, strings.Join(p.allowed.PageTypes, ", ")))
		return errRefused
	}
	return nil
}

// documentChooserInstance is a document chooser restricted to some file extensions.
type documentChooserInstance struct {
	DocumentID uint `json:"document_id"`

	typeID  string
	allowed streamfield.Constraints
	shownAs string
}

func (d *documentChooserInstance) Type() string                         { return d.typeID }
func (d *documentChooserInstance) ScalarKey() string                    { return "document_id" }
func (d *documentChooserInstance) Constraints() streamfield.Constraints { return d.allowed }
func (d *documentChooserInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{
		Label:       chooserLabel("Document Chooser", d.shownAs),
		Icon:        "file",
		Description: chooserDescription("Downloadable document", d.shownAs),
		Category:    "Chooser",
	}
}
func (d *documentChooserInstance) Validate() error { return nil }

func (d *documentChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if d.DocumentID == 0 {
		return "", nil
	}
	if err := d.check(ctx); err != nil {
		return "", refusal(err)
	}
	resolver := streamfield.ResolversFrom(ctx).Document
	if resolver == nil {
		return "", errors.New("document chooser requires a document resolver in the render context")
	}
	href, title, err := resolver(ctx, d.DocumentID)
	if err != nil {
		return "", err
	}
	link := strings.TrimSpace(title)
	if link == "" {
		link = "Download document"
	}
	return template.HTML(fmt.Sprintf(`<a class="document-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(link))), nil
}

// check verifies the reference against the allowed extensions.
func (d *documentChooserInstance) check(ctx context.Context) error {
	if len(d.allowed.DocumentTypes) == 0 {
		return nil
	}
	types := streamfield.ResolversFrom(ctx).DocumentType
	if types == nil {
		return nil
	}
	mime, err := types(ctx, d.DocumentID)
	if err != nil {
		return err
	}
	if !d.allowed.AllowsDocumentExt(streamfield.ExtOfMime(mime)) {
		logRefusal(d.typeID, fmt.Sprintf("document #%d (%s), which it does not allow (%s)",
			d.DocumentID, mime, strings.Join(d.allowed.DocumentTypes, ", ")))
		return errRefused
	}
	return nil
}

// imageChooserInstance is an image chooser restricted to some image formats.
type imageChooserInstance struct {
	ImageID uint `json:"image_id"`

	typeID  string
	allowed streamfield.Constraints
	shownAs string
}

func (i *imageChooserInstance) Type() string                         { return i.typeID }
func (i *imageChooserInstance) ScalarKey() string                    { return "image_id" }
func (i *imageChooserInstance) Constraints() streamfield.Constraints { return i.allowed }
func (i *imageChooserInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{
		Label:       chooserLabel("Image Chooser", i.shownAs),
		Icon:        "image",
		Description: chooserDescription("Image from the media library", i.shownAs),
		Category:    "Chooser",
	}
}
func (i *imageChooserInstance) Validate() error { return nil }

func (i *imageChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if i.ImageID == 0 {
		return "", nil
	}
	if err := i.check(ctx); err != nil {
		return "", refusal(err)
	}
	resolver := streamfield.ResolversFrom(ctx).Media
	if resolver == nil {
		return "", errors.New("image chooser requires a media resolver in the render context")
	}
	src, alt, err := resolver(ctx, i.ImageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<img src="%s" alt="%s" loading="lazy">`, html.EscapeString(src), html.EscapeString(alt))), nil
}

// check verifies the reference against the allowed formats.
func (i *imageChooserInstance) check(ctx context.Context) error {
	if len(i.allowed.ImageTypes) == 0 {
		return nil
	}
	types := streamfield.ResolversFrom(ctx).ImageType
	if types == nil {
		return nil
	}
	mime, err := types(ctx, i.ImageID)
	if err != nil {
		return err
	}
	if !i.allowed.AllowsImageExt(streamfield.ExtOfMime(mime)) {
		logRefusal(i.typeID, fmt.Sprintf("image #%d (%s), which it does not allow (%s)",
			i.ImageID, mime, strings.Join(i.allowed.ImageTypes, ", ")))
		return errRefused
	}
	return nil
}

// RegisterPageChooser registers a page chooser that accepts only published pages of
// the given types. With no types it accepts any page, drafts included.
func RegisterPageChooser(typeID string, protos ...page.PageInterface) streamfield.Block {
	types := make([]string, 0, len(protos))
	for _, proto := range protos {
		if proto == nil {
			panic("blocks: RegisterPageChooser(" + typeID + ") got a nil page prototype")
		}
		types = append(types, proto.ContentType())
	}
	inst := &pageChooserInstance{
		typeID:  typeID,
		allowed: streamfield.Constraints{PageTypes: types, LiveOnly: len(types) > 0},
		shownAs: describeTypes(types),
	}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &pageChooserInstance{typeID: typeID, allowed: inst.allowed, shownAs: inst.shownAs}
	})
	return inst
}

// RegisterDocumentChooser registers a document chooser restricted to the given
// extensions, such as "pdf". With no extensions it accepts any document.
func RegisterDocumentChooser(typeID string, extensions ...string) streamfield.Block {
	exts := normalizeList(extensions)
	inst := &documentChooserInstance{
		typeID:  typeID,
		allowed: streamfield.Constraints{DocumentTypes: exts},
		shownAs: describeTypes(exts),
	}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &documentChooserInstance{typeID: typeID, allowed: inst.allowed, shownAs: inst.shownAs}
	})
	return inst
}

// RegisterImageChooser registers an image chooser restricted to the given formats,
// such as "jpeg". With no formats it accepts any image.
func RegisterImageChooser(typeID string, formats ...string) streamfield.Block {
	exts := normalizeList(formats)
	inst := &imageChooserInstance{
		typeID:  typeID,
		allowed: streamfield.Constraints{ImageTypes: exts},
		shownAs: describeTypes(exts),
	}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &imageChooserInstance{typeID: typeID, allowed: inst.allowed, shownAs: inst.shownAs}
	})
	return inst
}

// normalizeList returns the extensions in canonical spelling, without empty ones.
func normalizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = streamfield.CanonicalExt(strings.TrimSpace(s)); s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// describeTypes renders an allowed set for the block picker: "PDF", "JPEG or PNG".
func describeTypes(items []string) string {
	if len(items) == 0 {
		return ""
	}
	labels := make([]string, 0, len(items))
	for _, item := range items {
		labels = append(labels, readableType(item))
	}
	if len(labels) == 1 {
		return labels[0]
	}
	return strings.Join(labels[:len(labels)-1], ", ") + " or " + labels[len(labels)-1]
}

// readableType spells one constraint for a reader: "PDF", "ProductPage".
func readableType(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return strings.ToUpper(s)
}

func chooserLabel(base, restriction string) string {
	if restriction == "" {
		return base
	}
	return base + " (" + restriction + ")"
}

func chooserDescription(base, restriction string) string {
	if restriction == "" {
		return base
	}
	return base + " — only " + restriction
}

// logRefusal logs a reference its block no longer allows.
func logRefusal(typeID, detail string) {
	slog.Error("gotail: streamfield: nothing rendered", "block", typeID, "reason", detail)
}

var errRefused = errors.New("block reference is outside the block's constraints")

// refusal drops errRefused, so that one stale reference does not fail the whole page.
func refusal(err error) error {
	if errors.Is(err, errRefused) {
		return nil
	}
	return err
}
