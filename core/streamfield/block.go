// Package streamfield implements the typed StreamField engine: a Block
// interface, a compile-time schema parameterized by allowed
// block types, a jsonb GORM serializer, validation and public rendering.
package streamfield

import (
	"context"
	"html/template"

	"github.com/a-h/templ"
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
	// AdminForm returns the Templ component for editing this block in admin.
	AdminForm() templ.Component
}

// BlockMeta holds display metadata for the admin UI.
type BlockMeta struct {
	Label       string
	Icon        string   // Icon name from the embedded icon set
	Description string   // Shown as tooltip in the block picker
	Category    string   // Grouping in the block picker: "Text", "Media", "Layout"
	MaxCount    int      // 0 = unlimited
	MinCount   int      // 0 = no minimum
}

// RawDefaulter is implemented by blocks whose stored value is a single raw
// payload under one JSON key. It lets a StructField default be given as the
// bare value (Default: true) instead of the full stored shape
// (Default: map[string]any{"value": true}); the value is wrapped under
// DefaultKey before validation. Blocks without a single raw key (e.g.
// block_quote, nested struct/stream fields) take defaults in their full
// stored JSON shape only.
type RawDefaulter interface {
	// DefaultKey is the JSON key holding this block's raw value.
	DefaultKey() string
}
