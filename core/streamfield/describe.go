package streamfield

import (
	"cmp"

	"gotail.org/internal/formfield"
)

type BlockOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// BlockField is one named field of a composite block, with either a primitive Kind or
// a nested Block.
type BlockField struct {
	Name  string    `json:"name"`
	Label string    `json:"label"`
	Kind  string    `json:"kind,omitempty"` // primitive kind; empty = nested block
	Block BlockView `json:"block,omitzero"`
	Help  string    `json:"help,omitempty"`
	// Required puts a star at the field. The block checks the value itself.
	Required bool `json:"required,omitempty"`
	// Optional is for a block that may be missing, and is as long as nobody has changed what it starts with.
	Optional bool `json:"optional,omitempty"`
	// Default pre-fills this field when a new block is added.
	Default any `json:"default,omitempty"`
	// NoSearch keeps the field out of the search, as the tag gotail:"nosearch" does.
	NoSearch bool `json:"-"`
}

// BlockView describes one block type for the admin UI. Kind selects the editor:
// text, email, url, regex, textarea, number, decimal, checkbox, date, time, datetime,
// rich_text, raw_html, embed, choice, multi_choice, page_chooser, document_chooser,
// image_chooser, snippet_chooser, list, struct, stream or raw_json.
type BlockView struct {
	Type         string        `json:"type"`
	Label        string        `json:"label"`
	Icon         string        `json:"icon,omitempty"`
	Description  string        `json:"description,omitempty"`
	Category     string        `json:"category,omitempty"`
	Kind         string        `json:"kind"`
	Options      []BlockOption `json:"options,omitempty"`       // choice, multi_choice
	Fields       []BlockField  `json:"fields,omitempty"`        // struct
	Allowed      []BlockView   `json:"allowed,omitempty"`       // stream
	Of           string        `json:"of,omitempty"`            // list: the kind of the chooser for each of its values, such as image_chooser
	TagBy        string        `json:"tag_by,omitempty"`        // list of snippets: the field of theirs in which one types them
	SnippetTypes []string      `json:"snippet_types,omitempty"` // snippet_chooser: the registered snippet table(s)
	// What a configured chooser accepts. Absent means anything.
	PageTypes     []string `json:"page_types,omitempty"`     // page_chooser: allowed content types
	DocumentTypes []string `json:"document_types,omitempty"` // document_chooser: allowed extensions
	ImageTypes    []string `json:"image_types,omitempty"`    // image_chooser: allowed formats, or any
	Min           *float64 `json:"min,omitempty"`            // number blocks: declared bounds (server-enforced); multi_choice and list: how many
	Max           *float64 `json:"max,omitempty"`
	Step          *float64 `json:"step,omitempty"`       // number blocks: stepper step (UI-only)
	MaxLength     int      `json:"max_length,omitempty"` // text blocks: the most characters (server-enforced)
	Features      Features `json:"features,omitzero"`    // rich text blocks: what the editor offers

	// Words returns what the search finds in a stored text, when that is no plain text.
	Words func(stored string) string `json:"-"`
}

// Features is what the editor of a rich text offers: everything, unless Only is set, but nothing of Without.
type Features = formfield.Offers

// Describer is implemented by blocks that describe their own editor for the admin UI.
type Describer interface {
	Describe() BlockView
}

// DescribeBlock returns the admin description of a block: its own, or else a form for its fields. If the admin cannot show
// any of them, it has an editor for the JSON.
func DescribeBlock(b Block) BlockView {
	d, ok := b.(Describer)
	if !ok {
		if own := formOf(b); own != nil {
			return own.describe(b)
		}
		return ViewOf(b, "raw_json")
	}
	v := d.Describe()
	v.Type = cmp.Or(v.Type, b.Type())
	v.Label = cmp.Or(v.Label, MetaOf(b).Label)
	return v
}

// MetaOf is what the block says about itself. Its label is its type in words, unless it has another one.
func MetaOf(b Block) (m BlockMeta) {
	if own, ok := b.(WithMeta); ok {
		m = own.Meta()
	}
	m.Label = cmp.Or(m.Label, formfield.Title(b.Type()))
	return m
}

// ViewOf is a BlockView with the metadata of b, and the editor for kind.
func ViewOf(b Block, kind string) BlockView {
	m := MetaOf(b)
	return BlockView{
		Type: b.Type(), Label: m.Label, Icon: m.Icon, Description: m.Description, Category: m.Category,
		Kind: kind,
	}
}

// DescribableSchema is any Schema, and any type that embeds one.
type DescribableSchema interface {
	AllowedBlocks() []Block
	isSchema() // the admin would lose what another struct holds besides blocks
}

// ValidatableSchema is implemented by schemas that can validate a whole stream.
type ValidatableSchema interface {
	Validate() error
}
