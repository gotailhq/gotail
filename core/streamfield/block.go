// Package streamfield implements the typed StreamField: the Block interface, the
// schema that lists the blocks a field allows, storage, validation and rendering.
package streamfield

import (
	"context"
	"html/template"
	"reflect"
	"strings"
)

// Block is implemented by every StreamField block type. To be on the site, it is also a WithTemplate or a WithHTML. It can be a
// WithMeta and a WithValidate as well.
type Block interface {
	// Type returns the unique string identifier, e.g. "rich_text". It is stored with the content.
	Type() string
}

// WithMeta is a block that has something to say in the admin, such as another label or an icon.
type WithMeta interface {
	Meta() BlockMeta
}

// WithValidate is a block with a rule of its own. Its error is for editors.
type WithValidate interface {
	Validate() error
}

// WithTemplate is a block that names its template: "templates/countdown.html". There {{.}} is the block.
type WithTemplate interface {
	TemplatePath() string
}

// WithHTML is a block that makes its HTML itself, unless it has a template. The HTML has to be safe.
type WithHTML interface {
	RenderPublic(ctx context.Context) (template.HTML, error)
}

var ours = reflect.TypeFor[BlockMeta]().PkgPath() + "/blocks"

// TemplateOf returns the template that b names. No project can give a method to a block of GoTail, so that has templates/blocks/TYPE.html,
// if there is such a file.
func TemplateOf(b Block) string {
	if own, ok := b.(WithTemplate); ok {
		return strings.TrimSpace(own.TemplatePath())
	}
	if reflect.Indirect(reflect.ValueOf(b)).Type().PkgPath() == ours {
		return "templates/blocks/" + b.Type() + ".html"
	}
	return ""
}

// BlockMeta holds display metadata for the admin UI. All of it may be empty.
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
