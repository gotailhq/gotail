// Package streamfield implements the typed StreamField engine: a Block
// interface, a compile-time schema parameterized by allowed
// block types, a jsonb GORM serializer, validation and public rendering.
package streamfield

import (
	"context"
	"html/template"
)

// Block is implemented by every StreamField block type.
type Block interface {
	// Type returns the unique string identifier, e.g. "rich_text".
	Type() string
	// Meta returns display metadata for the admin UI.
	Meta() BlockMeta
	// Validate validates the block's own fields.
	Validate() error
	// RenderPublic returns sanitized HTML for the public site.
	RenderPublic(ctx context.Context) (template.HTML, error)
}

// BlockMeta holds display metadata for the admin UI.
type BlockMeta struct {
	Label       string
	Icon        string // Icon name from the embedded icon set
	Description string // Shown as tooltip in the block picker
	Category    string // Grouping in the block picker: "Text", "Media", "Layout"
	MaxCount    int    // 0 = unlimited
	MinCount    int    // 0 = no minimum
}

// ScalarBlock is implemented by blocks whose stored payload is one JSON value
// instead of an object of named fields: CharBlock, RichTextBlock, the choosers.
// Such a payload is stored and emitted bare —
//
//	{"type":"char","value":"A short char field value"}
//
// — while a composite block keeps its object:
//
//	{"type":"block_quote","value":{"content":"…","citation":"…"}}
//
// ScalarKey names the JSON key that held the value in the object form
// ({"value":"…"}), which is what payloads stored before the bare shape existed
// decode from; both shapes are accepted on read.
type ScalarBlock interface {
	// ScalarKey is the JSON key holding this block's single value.
	ScalarKey() string
}

// RawDefaulter is implemented by blocks whose StructField default may be given
// as the bare value (Default: 3) instead of the full stored shape
// (Default: map[string]any{"snippet_id": 3}); the value is wrapped under
// DefaultKey before validation. Blocks that store a single value declare
// ScalarBlock instead — for them the bare value already is the stored shape.
// Blocks with neither (e.g. block_quote, nested struct/stream fields) take
// defaults in their full stored JSON shape only.
type RawDefaulter interface {
	// DefaultKey is the JSON key a bare default is wrapped under.
	DefaultKey() string
}
