package streamfield

import "slices"

// BlockOption is one choice of a choice or multiple_choice block.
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
	Block BlockView `json:"block,omitempty"`
	// Default pre-fills this field when a new block is added.
	Default any `json:"default,omitempty"`
}

// BlockView describes one block type for the admin UI. Kind selects the editor:
// text, email, url, regex, textarea, number, checkbox, date, time, datetime,
// rich_text, raw_html, embed, choice, multi_choice, page_chooser, document_chooser,
// image_chooser, snippet_chooser, struct, stream or raw_json.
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
	SnippetTypes []string      `json:"snippet_types,omitempty"` // snippet_chooser: the registered snippet table(s)
	// What a configured chooser accepts. Absent means anything.
	PageTypes     []string `json:"page_types,omitempty"`     // page_chooser: allowed content types
	DocumentTypes []string `json:"document_types,omitempty"` // document_chooser: allowed extensions
	ImageTypes    []string `json:"image_types,omitempty"`    // image_chooser: allowed formats
	LiveOnly      bool     `json:"live_only,omitempty"`      // page_chooser: published pages only
	Min           *float64 `json:"min,omitempty"`            // number blocks: declared bounds (server-enforced)
	Max           *float64 `json:"max,omitempty"`            // number blocks: declared bounds (server-enforced)
	Step          *float64 `json:"step,omitempty"`           // number blocks: stepper step (UI-only)
	MaxLength     int      `json:"max_length,omitempty"`     // text blocks: the most characters (server-enforced)
	Features      Features `json:"features,omitzero"`        // rich text blocks: what the editor offers

	// Words returns what the search finds in a stored text, when that is no plain text.
	Words func(stored string) string `json:"-"`
}

// Features is what the editor of a rich text offers: everything, unless Only is set, but nothing of Without.
type Features struct {
	Only    []string `json:"only,omitzero"`
	Without []string `json:"without,omitempty"`
}

func (f Features) IsAll() bool { return f.Only == nil && len(f.Without) == 0 }

func (f Features) Allows(name string) bool {
	return (f.Only == nil || slices.Contains(f.Only, name)) && !slices.Contains(f.Without, name)
}

// Describer is implemented by blocks that describe their own editor for the admin UI.
type Describer interface {
	Describe() BlockView
}

// DescribeBlock returns the admin description of a block. Blocks without a Describer
// get a raw JSON editor.
func DescribeBlock(b Block) BlockView {
	meta := b.Meta()
	if d, ok := b.(Describer); ok {
		v := d.Describe()
		if v.Type == "" {
			v.Type = b.Type()
		}
		if v.Label == "" {
			v.Label = meta.Label
		}
		return v
	}
	return BlockView{
		Type:        b.Type(),
		Label:       meta.Label,
		Icon:        meta.Icon,
		Description: meta.Description,
		Category:    meta.Category,
		Kind:        "raw_json",
	}
}

// DescribableSchema is implemented by schemas that expose their allowed blocks.
type DescribableSchema interface {
	AllowedBlocks() []Block
}

// ValidatableSchema is implemented by schemas that can validate a whole stream.
type ValidatableSchema interface {
	Validate() error
}
