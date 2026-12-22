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
	Icon        string
	Description string // Shown in the block picker
	Category    string // Grouping in the block picker, such as "Text"
	MaxCount    int    // 0 = unlimited
	MinCount    int    // 0 = no minimum
}

// ScalarBlock is implemented by blocks that store one bare JSON value instead of an
// object: {"type":"char","value":"Hello"}.
type ScalarBlock interface {
	// ScalarKey is the JSON key of the value in the object form, {"value":"Hello"}.
	ScalarKey() string
}

// RawDefaulter is implemented by blocks that store an object but accept a bare value
// as their StructField default.
type RawDefaulter interface {
	// DefaultKey is the JSON key a bare default is wrapped under.
	DefaultKey() string
}
