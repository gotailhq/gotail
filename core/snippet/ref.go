package snippet

import (
	"context"
	"html/template"

	"github.com/gotailhq/gotail/core/streamfield"
)

// Ref is a reference to one snippet of type T, stored as its ID.
type Ref[T SnippetInterface] uint

// ID returns the referenced snippet's primary key (0 = unset).
func (r Ref[T]) ID() uint { return uint(r) }

// SnippetTable returns T's table name. The admin recognizes Ref fields by this method.
func (r Ref[T]) SnippetTable() string {
	var t T
	return t.TableName()
}

// HTML renders the referenced snippet, or nothing when it is unset or fails to render.
func (r Ref[T]) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	renderer := streamfield.ResolversFrom(ctx).Snippet
	if renderer == nil {
		return ""
	}
	out, err := renderer(ctx, r.SnippetTable(), uint(r))
	if err != nil {
		return ""
	}
	return out
}
