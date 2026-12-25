package blocks

import (
	"context"
	"fmt"
	"html/template"
	"log/slog"
	"slices"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/streamfield"
)

// pageChooserInstance is a PageChooserBlock for published pages of some types.
type pageChooserInstance struct {
	PageChooserBlock
	typeID string
	types  []string // content types, empty for any page
}

func (p *pageChooserInstance) Type() string { return p.typeID }
func (p *pageChooserInstance) Meta() streamfield.BlockMeta {
	return onlyFor(p.PageChooserBlock.Meta(), p.types)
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
	case !live:
		return refuse(p.typeID, "page #%d, which is not published", p.PageID)
	case !slices.Contains(p.types, contentType):
		return refuse(p.typeID, "page #%d of type %q, which it does not allow (%s)", p.PageID, contentType, strings.Join(p.types, ", "))
	}
	return true, nil
}

// documentChooserInstance is a DocumentChooserBlock for some file extensions.
type documentChooserInstance struct {
	DocumentChooserBlock
	typeID     string
	extensions []string
}

func (d *documentChooserInstance) Type() string { return d.typeID }
func (d *documentChooserInstance) Meta() streamfield.BlockMeta {
	return onlyFor(d.DocumentChooserBlock.Meta(), d.extensions)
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

// imageChooserInstance is an ImageChooserBlock for some image formats.
type imageChooserInstance struct {
	ImageChooserBlock
	typeID  string
	formats []string
}

func (i *imageChooserInstance) Type() string { return i.typeID }
func (i *imageChooserInstance) Meta() streamfield.BlockMeta {
	return onlyFor(i.ImageChooserBlock.Meta(), i.formats)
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

func acceptsFile(ctx context.Context, typeID, what string, id uint, allowed []string, mimeOf func(context.Context, uint) (string, error)) (bool, error) {
	if id == 0 || len(allowed) == 0 || mimeOf == nil {
		return true, nil
	}
	mime, err := mimeOf(ctx, id)
	if err != nil {
		return false, err
	}
	if !slices.Contains(allowed, streamfield.CanonicalExt(streamfield.ExtOfMime(mime))) {
		return refuse(typeID, "%s #%d (%s), which it does not allow (%s)", what, id, mime, strings.Join(allowed, ", "))
	}
	return true, nil
}

// refuse logs why nothing is shown. It is no error: one stale reference does not fail the page.
func refuse(typeID, reason string, args ...any) (bool, error) {
	slog.Error("gotail: streamfield: nothing rendered", "block", typeID, "reason", fmt.Sprintf(reason, args...))
	return false, nil
}

// RegisterPageChooser registers a page chooser that accepts only published pages of
// the given types. With no types it accepts any page, drafts included.
//
//	blocks.RegisterPageChooser("page_chooser.shop",
//		&models.ProductPage{}, &models.VariantPage{})
//
// This one and the choosers for documents and images need a name for each set of what they
// accept, because a stored block holds only its type and an id. A stored reference that is
// no longer allowed renders nothing and is logged.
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

// RegisterDocumentChooser registers a document chooser restricted to the given
// extensions, such as "pdf". With no extensions it accepts any document.
func RegisterDocumentChooser(typeID string, extensions ...string) streamfield.Block {
	return streamfield.RegisterBlock(&documentChooserInstance{typeID: typeID, extensions: normalizeList(extensions)})
}

// RegisterImageChooser registers an image chooser restricted to the given formats,
// such as "jpeg". With no formats it accepts any image.
func RegisterImageChooser(typeID string, formats ...string) streamfield.Block {
	return streamfield.RegisterBlock(&imageChooserInstance{typeID: typeID, formats: normalizeList(formats)})
}

// normalizeList returns the extensions in canonical spelling, without empty ones. It takes "image/png"
// for "png".
func normalizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if strings.Contains(s, "/") {
			s = streamfield.ExtOfMime(s)
		}
		if s = streamfield.CanonicalExt(strings.TrimSpace(s)); s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// onlyFor adds what a chooser accepts to its wording: "Page Chooser (JPEG or PNG)".
func onlyFor(m streamfield.BlockMeta, allowed []string) streamfield.BlockMeta {
	if len(allowed) == 0 {
		return m
	}
	names := make([]string, len(allowed))
	for i, name := range allowed {
		if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
			names[i] = name[dot+1:] // "ProductPage"
		} else {
			names[i] = strings.ToUpper(name) // "PDF"
		}
	}
	only := names[0]
	if last := len(names) - 1; last > 0 {
		only = strings.Join(names[:last], ", ") + " or " + names[last]
	}
	m.Label += " (" + only + ")"
	m.Description += " — only " + only
	return m
}
