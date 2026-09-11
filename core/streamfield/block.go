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
