// Package sectionctx tells the hooks which pages are deleted or restored in one step. The search
// then does at the first page what would take long for each of thousands.
package sectionctx

import "context"

type key struct{}

// With is for the hooks of one section. What they change themselves gets a context without it: nil.
func With(ctx context.Context, pages any) context.Context {
	return context.WithValue(ctx, key{}, pages)
}

func Pages(ctx context.Context) any { return ctx.Value(key{}) }
