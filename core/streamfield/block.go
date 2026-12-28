// Package streamfield implements the typed StreamField: the Block interface, the
// schema that lists the blocks a field allows, storage, validation and rendering.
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
	Validate() error
	// RenderPublic returns sanitized HTML for the public site.
	RenderPublic(ctx context.Context) (template.HTML, error)
}

// BlockMeta holds display metadata for the admin UI.
type BlockMeta struct {
	Label       string
	Icon        string // "clock" or another name in frontend/src/blocks/block-icons.tsx, or a file in the static folder
	Description string // Shown where one chooses a block
	Category    string // The heading that it stands below there, such as "Text", or else "Made for this site"
	MaxCount    int    // 0 = unlimited
	MinCount    int    // 0 = no minimum
}

// ScalarBlock is implemented by blocks that store one bare JSON value instead of an
// object: {"type":"char","value":"Hello"}.
type ScalarBlock interface {
	// ScalarKey is the JSON key of the value in the object form, {"value":"Hello"}.
	ScalarKey() string
}
