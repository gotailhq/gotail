// Package blocks provides the built-in StreamField block types.
//
// RegisterAll registers those that need no configuration. The others are registered
// by name, with functions such as RegisterStreamBlock, RegisterChoiceBlock and
// RegisterPageChooser. A block with several fields is a struct of yours.
package blocks

import (
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

// All returns every built-in block that needs no configuration.
func All() []streamfield.Block {
	return []streamfield.Block{
		CharBlock{}, TextBlock{}, EmailBlock{}, IntegerBlock{}, FloatBlock{},
		DecimalBlock{}, RegexBlock{}, URLBlock{}, BooleanBlock{},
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

// humanize turns a type ID like "struct.blog_card" into "Blog card".
func humanize(typeID string) string { return formfield.Title(typeID) }
