package site

import (
	"context"
	"errors"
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
		Media:        h.Media.Shown,
		Document:     h.document,
		Snippet:      h.snippet,
		Page:         h.Pages.LiveAddress,
		PageInfo:     h.Pages.TypeOf,
		DocumentType: h.documentType,
		ImageType:    h.imageType,
		Block:        h.RenderBlock,
		Announce:     h.readTogether,
	}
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
	out, found, err := h.RenderSnippet(row)
	if errors.Is(err, inside.ErrEndless) && !inside.InTemplate() {
		h.Logger.Error("gotail: a snippet is shown without the others in it", "table", table, "id", id, "error", err)
		inside.Alone(func() { out, _, err = h.RenderSnippet(row) })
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
