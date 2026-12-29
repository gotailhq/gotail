package site

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"path"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/inside"
	"gotail.org/internal/together"
)

// Resolvers find what rich text and blocks refer to, in the database of this site.
func (h *Handler) Resolvers() streamfield.Resolvers {
	return streamfield.Resolvers{
		Media:        h.picture,
		Document:     h.document,
		Snippet:      h.snippet,
		Page:         h.livePage,
		PageInfo:     h.pageInfo,
		DocumentType: h.documentType,
		ImageType:    h.imageType,
		Block:        h.RenderBlock,
		Announce:     h.readTogether,
	}
}

// picture is an image as a text or a block shows it. Without a filter, as in a text, nobody has asked for a size, and the
// photo of a phone would be several megabytes. A GIF may move, which its copy does not.
func (h *Handler) picture(ctx context.Context, id uint, filter string) (streamfield.Rendition, error) {
	p, err := h.Media.Rendition(ctx, id, filter)
	if err != nil || filter != "" || max(p.Width, p.Height) <= widest {
		return p, err
	}
	if ext, err := h.imageType(ctx, id); err != nil || ext == ".gif" {
		return p, err
	}
	highest := widest
	if p.Height > p.Width { // a long screenshot would become a narrow strip
		highest = 16383 // where WebP ends
	}
	return h.Media.Rendition(ctx, id, fmt.Sprintf("max-%dx%d|format-webp", widest, highest))
}

const widest = 1600 // in pixels, twice as wide as most texts are; also in internal/admin

func (h *Handler) livePage(ctx context.Context, id uint) (url, title string, err error) {
	var base page.BasePage
	if err := together.First(h.DB.WithContext(ctx), &base, id); err != nil || !base.Live {
		return "", "", fmt.Errorf("page %d is not live", id)
	}
	if url = base.URL(); url == "" {
		return "", "", fmt.Errorf("page %d has no address, because it belongs to no site", id)
	}
	return url, base.Title, nil
}

func (h *Handler) pageInfo(ctx context.Context, id uint) (contentType string, live bool, err error) {
	var base page.BasePage
	if err := together.First(h.DB.WithContext(ctx), &base, id); err != nil {
		return "", false, err
	}
	return base.ContentType, base.Live, nil
}

func (h *Handler) document(ctx context.Context, id uint) (url, title string, err error) {
	m := media.NewDocument()
	if err := together.First(h.DB.WithContext(ctx), m, id); err != nil {
		return "", "", err
	}
	return m.Base().URL(), m.Base().Title, nil
}

func (h *Handler) documentType(ctx context.Context, id uint) (ext string, err error) {
	m := media.NewDocument()
	err = together.First(h.DB.WithContext(ctx), m, id)
	return path.Ext(m.Base().File), err
}

func (h *Handler) imageType(ctx context.Context, id uint) (ext string, err error) {
	m := media.NewImage()
	err = together.First(h.DB.WithContext(ctx), m, id)
	return path.Ext(m.Base().File), err
}

// snippet is an entry as its own template has it, or else as its type says.
func (h *Handler) snippet(ctx context.Context, table string, id uint) (template.HTML, error) {
	if inside.IsAlone() {
		return "", nil
	}
	row, err := snippet.Find(ctx, table, id)
	if err != nil {
		return "", err
	}
	out, found, err := h.RenderSnippet(table, row)
	if errors.Is(err, inside.ErrEndless) && !inside.InTemplate() {
		h.Logger.Error("gotail: a snippet is shown without the others in it", "table", table, "id", id, "error", err)
		inside.Alone(func() { out, _, err = h.RenderSnippet(table, row) })
	}
	if found {
		return out, err
	}
	return snippet.RenderHTML(row), nil
}

func (h *Handler) readTogether(kind string, ids []uint) {
	table, ok := map[string]string{"page": page.BasePage{}.TableName(), "image": media.ImageTable(), "document": media.DocumentTable()}[kind]
	if !ok {
		table = kind // of a snippet
	}
	together.Note(h.DB, table, ids)
}
