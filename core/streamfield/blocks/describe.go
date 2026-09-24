package blocks

import (
	"sort"

	"github.com/gotailhq/gotail/core/streamfield"
)

// metaView builds a BlockView from a block's admin metadata plus the editor
// kind that renders it.
func metaView(b streamfield.Block, kind string) streamfield.BlockView {
	m := b.Meta()
	return streamfield.BlockView{
		Type:        b.Type(),
		Label:       m.Label,
		Icon:        m.Icon,
		Description: m.Description,
		Category:    m.Category,
		Kind:        kind,
	}
}

// ---------------------------------------------------------------------------
// Field primitives
// ---------------------------------------------------------------------------

func (b CharBlock) Describe() streamfield.BlockView {
	return metaView(b, "text")
}

func (b TextBlock) Describe() streamfield.BlockView {
	return metaView(b, "textarea")
}

func (b EmailBlock) Describe() streamfield.BlockView {
	return metaView(b, "email")
}

func (b IntegerBlock) Describe() streamfield.BlockView {
	return metaView(b, "number")
}

func (b FloatBlock) Describe() streamfield.BlockView {
	return metaView(b, "number")
}

func (b DecimalBlock) Describe() streamfield.BlockView {
	return metaView(b, "number")
}

func (b RegexBlock) Describe() streamfield.BlockView {
	return metaView(b, "regex")
}

func (b URLBlock) Describe() streamfield.BlockView {
	return metaView(b, "url")
}

func (b BooleanBlock) Describe() streamfield.BlockView {
	return metaView(b, "checkbox")
}

func (b DateBlock) Describe() streamfield.BlockView {
	return metaView(b, "date")
}

func (b TimeBlock) Describe() streamfield.BlockView {
	return metaView(b, "time")
}

func (b DateTimeBlock) Describe() streamfield.BlockView {
	return metaView(b, "datetime")
}

func (b RichTextBlock) Describe() streamfield.BlockView {
	return metaView(b, "rich_text")
}

func (b RawHTMLBlock) Describe() streamfield.BlockView {
	return metaView(b, "raw_html")
}

// BlockQuoteBlock stores plain strings, so its fields are simple kinds rather
// than nested block payloads.
func (b BlockQuoteBlock) Describe() streamfield.BlockView {
	v := metaView(b, "struct")
	v.Fields = []streamfield.BlockField{
		{Name: "content", Label: "Content", Kind: "textarea"},
		{Name: "citation", Label: "Citation", Kind: "text"},
	}
	return v
}

// ---------------------------------------------------------------------------
// Choice blocks (configurable, registered by name)
// ---------------------------------------------------------------------------

func (c *choiceInstance) Describe() streamfield.BlockView {
	v := metaView(c, "choice")
	v.Options = optionsToBlockOptions(c.Options)
	return v
}

func (c *multiChoiceInstance) Describe() streamfield.BlockView {
	v := metaView(c, "multi_choice")
	v.Options = optionsToBlockOptions(c.Options)
	return v
}

func optionsToBlockOptions(in []ChoiceOption) []streamfield.BlockOption {
	out := make([]streamfield.BlockOption, 0, len(in))
	for _, o := range in {
		out = append(out, streamfield.BlockOption{Value: o.Value, Label: o.Label})
	}
	return out
}

// ---------------------------------------------------------------------------
// Composition blocks (configurable, registered by name)
// ---------------------------------------------------------------------------

func (s *structInstance) Describe() streamfield.BlockView {
	v := metaView(s, "struct")
	fields := make([]streamfield.BlockField, 0, len(s.fields))
	for _, f := range s.fields {
		bf := streamfield.BlockField{
			Name:  f.Name,
			Label: humanize(f.Name),
			Block: streamfield.DescribeBlock(f.Block),
		}
		// Defaults are resolved per form description, so a func() any is
		// re-evaluated on every request — the same dynamic semantics as
		// snippet/setting Defaults(). The SPA receives the stored shape: a
		// single-value block is served its bare value, a composite block its
		// object.
		if d, ok := resolveDefault(f.Default); ok {
			bf.Default = defaultPayload(f.Block, d)
		}
		fields = append(fields, bf)
	}
	v.Fields = fields
	return v
}

func (s *streamInstance) Describe() streamfield.BlockView {
	v := metaView(s, "stream")
	ids := make([]string, 0, len(s.allowed))
	for id := range s.allowed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	allowed := make([]streamfield.BlockView, 0, len(ids))
	for _, id := range ids {
		if b, ok := streamfield.LookupBlock(id); ok {
			allowed = append(allowed, streamfield.DescribeBlock(b))
		}
	}
	v.Allowed = allowed
	return v
}

// ---------------------------------------------------------------------------
// Chooser blocks
// ---------------------------------------------------------------------------

func (b PageChooserBlock) Describe() streamfield.BlockView {
	return metaView(b, "page_chooser")
}

func (b DocumentChooserBlock) Describe() streamfield.BlockView {
	return metaView(b, "document_chooser")
}

func (b ImageChooserBlock) Describe() streamfield.BlockView {
	return metaView(b, "image_chooser")
}

// A registered chooser describes its restriction on top of its kind, so the
// admin's picker offers only what the block accepts. An empty list is left out
// of the response (omitempty): "no list" is "anything", not "nothing".

func (p *pageChooserInstance) Describe() streamfield.BlockView {
	v := metaView(p, "page_chooser")
	v.PageTypes = p.allowed.PageTypes
	v.LiveOnly = p.allowed.LiveOnly
	return v
}

func (d *documentChooserInstance) Describe() streamfield.BlockView {
	v := metaView(d, "document_chooser")
	v.DocumentTypes = d.allowed.DocumentTypes
	return v
}

func (i *imageChooserInstance) Describe() streamfield.BlockView {
	v := metaView(i, "image_chooser")
	v.ImageTypes = i.allowed.ImageTypes
	return v
}

// snippetRefInstance describes itself with the single registered table, so
// the SPA modal offers only that type's snippets.
func (c *snippetRefInstance) Describe() streamfield.BlockView {
	v := metaView(c, "snippet_chooser")
	v.SnippetTypes = []string{c.Table}
	return v
}

func (b EmbedBlock) Describe() streamfield.BlockView {
	return metaView(b, "embed")
}
