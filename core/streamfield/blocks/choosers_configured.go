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

// Configured choosers: a page, document or image chooser that accepts only
// certain targets.
//
// The plain choosers (PageChooserBlock and friends) accept anything, which is
// what a schema usually wants. These are for where that is not enough: a product
// card that must point at a product page, a "download the brochure" block that
// must hold a PDF, a portrait slot that must hold a raster image.
//
// Each is registered by name like every other configurable block, and one name
// covers one set of allowed types. That is not a formality: a stored block holds
// the target id and the type id, nothing else, so the constraint is recovered
// from the registry when the block is read back. Two schemas wanting different
// sets need different names —
//
//	blocks.RegisterPageChooser("page_chooser.product", &models.ProductPage{})
//	blocks.RegisterPageChooser("page_chooser.shop",
//		&models.ProductPage{}, &models.VariantPage{})
//
// — and one schema wanting the same set in two places should register it once,
// in a package-level var both use. Registering a name twice panics, so a
// constraint can never be silently replaced by another one.
//
// The check is enforced in two places, and they ask the same question: the
// admin's picker, which is told what the block allows and offers nothing else,
// and the renderer, which refuses a stored reference the block no longer allows
// (rendering nothing, and logging why) rather than failing the page.

// pageChooserInstance is a registered page chooser with its allowed types.
//
// Config and payload share one type: the fields carrying the configuration are
// unexported, so json.Unmarshal writes the stored payload ({"page_id": 12}) into
// PageID and leaves the constraint alone.
type pageChooserInstance struct {
	// PageID is the decoded payload.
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

// Validate has nothing to check: whether the reference is allowed depends on
// the referenced row, and a validator has no database and no context. The rule
// is enforced where the answer exists — by the picker, which is told what the
// block allows, and by the render path, which refuses a reference the block no
// longer allows (see check).
func (p *pageChooserInstance) Validate() error { return nil }

func (p *pageChooserInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if p.PageID == 0 {
		return "", nil
	}
	if err := p.check(ctx); err != nil {
		return "", refusal(err) // a refused reference is content; anything else is a failure
	}
	resolver := streamfield.PageResolverFrom(ctx)
	if resolver == nil {
		return "", errors.New("page chooser requires a page resolver in the render context")
	}
	href, err := resolver(ctx, p.PageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">View page</a>`, html.EscapeString(href))), nil
}

// check verifies the reference against the allowed types and the publish rule.
// A missing resolver means the application installed none: the block then
// renders what it has, because the picker is still the guard and refusing on
// ignorance would break projects that never configured the extra resolvers.
func (p *pageChooserInstance) check(ctx context.Context) error {
	info := streamfield.PageInfoResolverFrom(ctx)
	if info == nil {
		return nil
	}
	contentType, live, err := info(ctx, p.PageID)
	if err != nil {
		return err // a reference that cannot be read at all is the caller's problem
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

// documentChooserInstance is a registered document chooser restricted to a set
// of file extensions.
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
	resolver := streamfield.DocumentResolverFrom(ctx)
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
	types := streamfield.DocumentTypeResolverFrom(ctx)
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

// imageChooserInstance is a registered image chooser restricted to a set of
// image formats.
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
	resolver := streamfield.MediaResolverFrom(ctx)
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
	types := streamfield.ImageTypeResolverFrom(ctx)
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

// RegisterPageChooser registers a page chooser that accepts only pages of
// the given types, under a name of its own. With no prototypes it accepts any
// page, which is what the built-in "page_chooser" is — including drafts, so
// existing content keeps working.
//
// With types, the reference is also held to published pages: an editor fills a
// product card in to show a product, and a draft shows nothing. The picker
// reflects that by not offering drafts.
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

// RegisterDocumentChooser registers a document chooser restricted to the
// given extensions ("pdf", "docx"), under a name of its own. With no extensions
// it accepts any document.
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

// RegisterImageChooser registers an image chooser restricted to the given
// formats ("jpeg", "png", "webp", "svg"), under a name of its own. With no
// formats it accepts any image.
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

// normalizeList spells extensions the way constraints compare them (see
// streamfield.CanonicalExt), so a registered list has one spelling however it
// was written.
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

// describeTypes renders an allowed set for the block picker: "PDF", "JPEG or
// PNG". Empty means "anything", which the caller's wording already covers.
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

// readableType spells one constraint for a reader: a format is upper-cased
// ("pdf" -> "PDF"), a content type keeps its last segment
// ("shop.ProductPage" -> "ProductPage").
func readableType(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return strings.ToUpper(s)
}

// chooserLabel names a chooser in the block picker, with its restriction when it
// has one.
func chooserLabel(base, restriction string) string {
	if restriction == "" {
		return base
	}
	return base + " (" + restriction + ")"
}

// chooserDescription states what a chooser accepts.
func chooserDescription(base, restriction string) string {
	if restriction == "" {
		return base
	}
	return base + " — only " + restriction
}

// logRefusal reports a reference that its block no longer allows. Rendering
// nothing is deliberate: the constraint is editorial, so a stale reference is a
// content problem rather than a reason to fail a whole page. The log is what
// makes it findable.
func logRefusal(typeID, detail string) {
	slog.Error("gotail: streamfield: nothing rendered", "block", typeID, "reason", detail)
}

// errRefused is what a render check returns when a reference is outside its
// block's constraints. It never reaches a caller: the block that asked has
// already logged and renders nothing.
var errRefused = errors.New("block reference is outside the block's constraints")

// refusal turns a failed check into what the render call should report: nothing
// at all for a reference the block refuses — that is a content problem, and
// failing the whole page over it would be worse than the missing link — and the
// error itself for anything else, which the plain choosers report too.
func refusal(err error) error {
	if errors.Is(err, errRefused) {
		return nil
	}
	return err
}
