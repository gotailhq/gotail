package blocks

import (
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
)

type adder = func(kind string, id uint)

func (b RichTextBlock) References(add adder)        { richtext.References(b.HTML, add) }
func (b PageChooserBlock) References(add adder)     { add("page", b.PageID) }
func (b DocumentChooserBlock) References(add adder) { add("document", b.DocumentID) }
func (b ImageChooserBlock) References(add adder)    { add("image", b.ImageID) }
func (c *snippetRefInstance) References(add adder)  { add(c.Table, c.SnippetID) }

func (s *structInstance) References(add adder) {
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if r, ok := b.(streamfield.ReferringBlock); ok && err == nil {
			r.References(add)
		}
	}
}

func (s *streamInstance) References(add adder) {
	for _, item := range s.items {
		b, err := streamfield.DecodeItem(s.allowed, item)
		if r, ok := b.(streamfield.ReferringBlock); ok && err == nil {
			r.References(add)
		}
	}
}
