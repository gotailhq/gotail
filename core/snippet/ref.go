package snippet

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/streamfield"
	"gotail.org/internal/inside"
	"gotail.org/internal/logs"
	"gotail.org/internal/plain"
	"gotail.org/internal/together"
)

// Ref is a reference to one snippet of type T, stored as its ID.
type Ref[T SnippetInterface] uint

// UseDefaultDB sets the process-wide database that Get asks.
func UseDefaultDB(db *gorm.DB) { defaultDB.Store(&db) }

var defaultDB atomic.Pointer[*gorm.DB]

// database is that of gotail.New, or what a program without it uses.
func database() *gorm.DB {
	if db := defaultDB.Load(); db != nil {
		return *db
	}
	return plain.DB()
}

// QueryClauses is for GORM: a program without gotail.New has the database from here.
func (Ref[T]) QueryClauses(*schema.Field) []clause.Interface { return plain.Clauses() }

// Get is the snippet, an empty one when none is chosen: {{.Author.Get.Name}}.
func (r Ref[T]) Get() (T, error) {
	out, err := empty[T](), error(nil)
	db := database()
	if r == 0 || db == nil {
		return out, nil
	}
	if err = together.First(db, &out, uint(r)); errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return out, err
}

// Find loads one snippet of a registered type, as a pointer to it. Its blocks get ctx.
func Find(ctx context.Context, table string, id uint) (any, error) {
	reg, ok := LookupSnippet(table)
	db := database()
	if !ok || db == nil {
		return nil, fmt.Errorf("snippet: no registered type has the table %q", table)
	}
	row := reg.New()
	if err := together.First(db, row, id); err != nil {
		return row, err
	}
	streamfield.Bind(inside.Entry(logs.About(ctx, "snippet", fmt.Sprint(table, "/", id)), table, id), row)
	return row, nil
}

func Empty(table string) any {
	if reg, ok := LookupSnippet(table); ok {
		return reg.New()
	}
	return nil
}

func (r Ref[T]) ID() uint { return uint(r) }

// SnippetTable returns T's table name. The admin recognizes Ref fields by this method.
func (r Ref[T]) SnippetTable() string {
	return empty[T]().TableName()
}

func empty[T any]() (out T) {
	if t := reflect.TypeFor[T](); t.Kind() == reflect.Pointer {
		out = reflect.New(t.Elem()).Interface().(T)
	}
	return out
}

// HTML renders the referenced snippet, or nothing when it is unset. It logs a failure.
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
		inside.EndAll(err)
		logs.Default().Error("gotail: snippet left out", "table", r.SnippetTable(), "id", uint(r), "error", err)
	}
	return out
}
