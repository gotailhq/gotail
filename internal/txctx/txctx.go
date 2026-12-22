// Package txctx carries the database handle of a page store to the hooks that it runs. A
// hook then sees what the project's own transaction has written so far.
package txctx

import (
	"context"

	"gorm.io/gorm"
)

type key struct{}

func With(ctx context.Context, db *gorm.DB) context.Context { return context.WithValue(ctx, key{}, db) }

func Has(ctx context.Context) bool { return ctx.Value(key{}) != nil }

// From returns the handle in ctx, or else db.
func From(ctx context.Context, db *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(key{}).(*gorm.DB); ok {
		db = tx
	}
	return db.WithContext(ctx)
}
