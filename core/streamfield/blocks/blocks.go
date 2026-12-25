// Package blocks provides the built-in StreamField block types.
//
// RegisterAll registers those that need no configuration. The others are registered
// by name, with functions such as RegisterStructBlock, RegisterStreamBlock,
// RegisterChoiceBlock and RegisterPageChooser.
package blocks

import (
	"strings"
	"unicode"

	"gotail.org/core/streamfield"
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
func humanize(typeID string) string {
	s := typeID
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return typeID
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
