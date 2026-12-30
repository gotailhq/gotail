// Package sectionctx tells the hooks which pages change in one step, such as a section that is deleted. The search then does at the
// first page what would take long for each of thousands.
package sectionctx

import "context"

type (
	key    struct{}
	isBack struct{}
)

// With is for the hooks of one step. pages are what the hooks get, in the same order. What they change themselves gets a context
// without it: nil.
func With(ctx context.Context, pages any) context.Context {
	return context.WithValue(ctx, key{}, pages)
}

// Step returns all pages of the step for the first of them, and none for the others. A page that changes alone is a step of its own.
func Step[P comparable](ctx context.Context, p P) []P {
	all, _ := ctx.Value(key{}).([]P)
	switch {
	case len(all) == 0:
		return []P{p}
	case all[0] == p:
		return all
	}
	return nil
}

// Back is for pages that come out of the trash bin.
func Back(ctx context.Context) context.Context { return context.WithValue(ctx, isBack{}, true) }

func IsBack(ctx context.Context) bool { return ctx.Value(isBack{}) != nil }
