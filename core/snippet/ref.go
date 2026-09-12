package snippet

import (
	"context"
	"html/template"

	"github.com/gotailhq/gotails/core/streamfield"
)

// Ref is a typed reference to one snippet of type T: the model stores only
// the snippet ID in a plain integer column, and the snippet type is fixed at
// compile time by T. Rendering materializes the snippet through the
// process-wide SnippetRenderer, the same path SnippetChooserBlock uses.
type Ref[T SnippetInterface] uint

// ID returns the referenced snippet's primary key (0 = unset).
func (r Ref[T]) ID() uint { return uint(r) }

// SnippetTable returns T's table name. It doubles as the marker the admin
// form machinery uses to recognize Ref fields, since generic instantiations
// are distinct types and cannot be matched by exact type.
func (r Ref[T]) SnippetTable() string {
	var t T
	return t.TableName()
}

// HTML renders the referenced snippet for public templates; the zero value
// or a failed resolution renders nothing instead of failing the page.
func (r Ref[T]) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	renderer := streamfield.SnippetRendererFrom(ctx)
	if renderer == nil {
		return ""
	}
	out, err := renderer(ctx, r.SnippetTable(), uint(r))
	if err != nil {
		return ""
	}
	return out
}
