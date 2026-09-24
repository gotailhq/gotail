package streamfield

// BlockOption is one choice of a choice or multiple_choice block.
type BlockOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// BlockField is one named field of a composite block (e.g. a struct block).
// Two shapes are supported:
//   - Kind set: the field holds a simple primitive value (text, number, ...).
//   - Kind empty: the field holds a nested block payload described by Block.
type BlockField struct {
	Name  string    `json:"name"`
	Label string    `json:"label"`
	Kind  string    `json:"kind,omitempty"` // primitive kind; empty = nested block
	Block BlockView `json:"block,omitempty"`
	// Default pre-fills this field when a new block is added (resolved from
	// the StructField's literal value or func() any). Zero-shape values
	// (""/0/false) are omitted by omitempty and render identically to no
	// default.
	Default any `json:"default,omitempty"`
}

// BlockView describes one block type for the admin UI. Kind selects the
// editor: text, email, url, regex, textarea, number, checkbox, date, time,
// datetime, rich_text, raw_html, embed, choice, multi_choice, page_chooser,
// document_chooser, image_chooser, image, snippet_chooser, struct (Fields),
// stream (Allowed) or raw_json (fallback for blocks without a description).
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
	// A configured chooser's restriction, so the picker offers nothing the
	// block would refuse. Empty/absent means unconstrained.
	PageTypes     []string `json:"page_types,omitempty"`     // page_chooser: allowed content types
	DocumentTypes []string `json:"document_types,omitempty"` // document_chooser: allowed extensions
	ImageTypes    []string `json:"image_types,omitempty"`    // image_chooser: allowed formats
	LiveOnly      bool     `json:"live_only,omitempty"`      // page_chooser: published pages only
	Min           *float64 `json:"min,omitempty"`            // number blocks: declared bounds (server-enforced)
	Max           *float64 `json:"max,omitempty"`            // number blocks: declared bounds (server-enforced)
	Step          *float64 `json:"step,omitempty"`           // number blocks: stepper step (UI-only)
}

// Describer is implemented by blocks that know how to describe their own
// editable fields for the admin UI.
type Describer interface {
	Describe() BlockView
}

// DescribeBlock returns the admin description of a block prototype. Blocks
// without a Describer fall back to a raw-JSON editor so custom app blocks
// keep working without extra code.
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

// DescribableSchema is implemented by streamfield schemas that expose their
// allowed block prototypes for admin form description.
type DescribableSchema interface {
	AllowedBlocks() []Block
}

// ValidatableSchema is implemented by streamfield schemas that can validate a
// whole stored value (used when the admin saves an edited stream).
type ValidatableSchema interface {
	Validate() error
}
