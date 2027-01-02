// Package blocks provides the built-in StreamField block types.
//
// Any other block is a struct of the project, whose fields are its form: a number with limits, a choice, a page of one type.
package blocks

import (
	"gotail.org/core/streamfield"
)

// All returns every built-in block.
func All() []streamfield.Block {
	return []streamfield.Block{
		CharBlock{}, TextBlock{}, EmailBlock{}, IntegerBlock{}, FloatBlock{},
		DecimalBlock{}, URLBlock{}, BooleanBlock{},
		DateBlock{}, TimeBlock{}, DateTimeBlock{}, RichTextBlock{}, RawHTMLBlock{},
		BlockQuoteBlock{}, PageChooserBlock{}, DocumentChooserBlock{},
		ImageChooserBlock{}, EmbedBlock{},
	}
}

func RegisterAll() {
	for _, b := range All() {
		if _, ok := streamfield.LookupBlock(b.Type()); !ok {
			streamfield.RegisterBlock(b)
		}
	}
}
