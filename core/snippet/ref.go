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
func (r Ref[T]) Get() (T, error) { return placed[T]{context.Background(), r}.Get() }

// HTML renders the referenced snippet, or nothing when it is unset. It logs a failure.
func (r Ref[T]) HTML() template.HTML { return placed[T]{context.Background(), r}.HTML() }

// For is r in a template, whose Get and HTML are the ones above. The blocks of the snippet then know who visits the page.
func (r Ref[T]) For(ctx context.Context) any { return placed[T]{ctx, r} }

type placed[T SnippetInterface] struct {
	ctx context.Context
	ref Ref[T]
}

func (p placed[T]) Get() (T, error) {
	out, db := empty[T](), database()
	if p.ref == 0 || db == nil {
		return out, nil
	}
	err := together.First(db, &out, uint(p.ref))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return out, nil
	}
	if err == nil {
		row := reflect.ValueOf(&out)
		if row.Elem().Kind() == reflect.Pointer {
			row = row.Elem()
		}
		streamfield.Bind(Showing(p.ctx, out.TableName(), uint(p.ref)), row.Interface())
	}
	return out, err
}

func (p placed[T]) HTML() template.HTML {
	if p.ref == 0 {
		return ""
	}
	renderer := streamfield.ResolversFrom(p.ctx).Snippet
	if renderer == nil {
		return ""
	}
	out, err := renderer(p.ctx, p.ref.SnippetTable(), uint(p.ref))
	if err != nil {
		inside.EndAll(err)
		logs.For(p.ctx).Error("gotail: snippet left out", "table", p.ref.SnippetTable(), "id", uint(p.ref), "error", err)
	}
	return out
}

// Showing is ctx for the blocks of an entry.
func Showing(ctx context.Context, table string, id uint) context.Context {
	return inside.Entry(logs.About(ctx, "snippet", fmt.Sprint(table, "/", id)), table, id)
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
	streamfield.Bind(Showing(ctx, table, id), row)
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
