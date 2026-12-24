package snippet

import (
	"context"
	"errors"
	"html/template"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/internal/lookup"
)

// Ref is a reference to one snippet of type T, stored as its ID.
type Ref[T SnippetInterface] uint

// UseDefaultDB sets the process-wide database that Get asks.
func UseDefaultDB(db *gorm.DB) { defaultDB.Store(&db) }

var defaultDB atomic.Pointer[*gorm.DB]

// Get is the snippet, an empty one when none is chosen: {{.Author.Get.Name}}.
func (r Ref[T]) Get() (out T, err error) {
	db := defaultDB.Load()
	if r == 0 || db == nil {
		return out, nil
	}
	if err = lookup.First(*db, &out, uint(r)); errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return out, err
}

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
