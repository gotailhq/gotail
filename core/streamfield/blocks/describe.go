package blocks

import (
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
)

func (b CharBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "text")
	v.MaxLength = b.limit()
	return v
}

func (b TextBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "textarea")
}

func (b EmailBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "email")
}

func (b IntegerBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "number")
}

func (b FloatBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "number")
}

func (b DecimalBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "decimal")
}

func (b RegexBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "regex")
}

func (b URLBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "url")
}

func (b BooleanBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "checkbox")
}

func (b DateBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "date")
}

func (b TimeBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "time")
}

func (b DateTimeBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "datetime")
}

func (b RichTextBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "rich_text")
	v.Words = richtext.Words
	return v
}

func (r *richTextInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(r, "rich_text")
	v.Words, v.Features = richtext.Words, r.offers
	return v
}

func (b RawHTMLBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "raw_html")
}

func (b BlockQuoteBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "struct")
	v.Fields = []streamfield.BlockField{
		{Name: "content", Label: "Content", Kind: "textarea"},
		{Name: "citation", Label: "Citation", Kind: "text"},
	}
	return v
}

func (c *choiceInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "choice")
	v.Options = c.Options
	return v
}

func (c *multiChoiceInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "multi_choice")
	v.Options = c.Options
	return v
}

func (s *structInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(s, "struct")
	fields := make([]streamfield.BlockField, 0, len(s.fields))
	for _, f := range s.fields {
		bf := streamfield.BlockField{
			Name:  f.Name,
			Label: humanize(f.Name),
			Block: streamfield.DescribeBlock(f.Block),
		}
		// A func() any default is called again for every form.
		if d, ok := resolveDefault(f.Default); ok {
			bf.Default = d
		}
		fields = append(fields, bf)
	}
	v.Fields = fields
	return v
}

func (s *streamInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(s, "stream")
	v.Allowed = make([]streamfield.BlockView, 0, len(s.allowed))
	for _, b := range s.allowed {
		v.Allowed = append(v.Allowed, streamfield.DescribeBlock(b))
	}
	return v
}

func (b PageChooserBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "page_chooser")
}

func (b DocumentChooserBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "document_chooser")
}

func (b ImageChooserBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "image_chooser")
}

func (p *pageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(p, "page_chooser")
	v.PageTypes = p.types
	v.LiveOnly = len(p.types) > 0
	return v
}

func (d *documentChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(d, "document_chooser")
	v.DocumentTypes = d.extensions
	return v
}

func (i *imageChooserInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(i, "image_chooser")
	v.ImageTypes = i.formats
	return v
}

func (c *snippetRefInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "snippet_chooser")
	v.SnippetTypes = []string{c.Table}
	return v
}

func (b EmbedBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "embed")
}
