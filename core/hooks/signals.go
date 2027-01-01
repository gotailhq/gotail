package hooks

import (
	"context"
	"reflect"
)

// BeforeSave runs before a model is created or updated. An error refuses the save and
// goes back to the editor.
func BeforeSave[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("BeforeSave", HookBeforeSave, fn, models)
}

// AfterSave runs after a model has been created or updated.
func AfterSave[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("AfterSave", HookAfterSave, fn, models)
}

// AfterDelete runs after a model has been deleted, and receives it as it was before.
func AfterDelete[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("AfterDelete", HookAfterDelete, fn, models)
}

// AfterPublish runs after a page has gone online: a new one, or one that was offline.
func AfterPublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterPublish", HookAfterPublish, fn, models)
}

// AfterUpdate runs after a page that is online has changed, as soon as visitors see it.
func AfterUpdate[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterUpdate", HookAfterUpdate, fn, models)
}

// AfterUnpublish runs after a page has been taken offline.
func AfterUnpublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterUnpublish", HookAfterUnpublish, fn, models)
}

// AfterMove runs after a page's URL has changed, by a move or a new slug, with the old
// and the new URL. It does not run for the pages below it.
func AfterMove[T any](fn func(ctx context.Context, p T, from, to string) error, models ...Model) {
	on("AfterMove", HookAfterMove, models, func(ctx context.Context, p T, more []any) error {
		return fn(ctx, p, more[0].(string), more[1].(string))
	})
}

// Review is what a handler hears about the review of a page. The accounts are ids.
type Review struct {
	SubmittedBy uint
	Note        string
	DecidedBy   uint
	Comment     string // what has to change, when the page is sent back
}

// AfterSubmit runs when somebody asks for a review of a page.
func AfterSubmit[T any](fn func(ctx context.Context, p T, r Review) error, models ...Model) {
	reviewed("AfterSubmit", HookAfterSubmit, fn, models)
}

// AfterApprove runs when a reviewer has approved a page, after AfterPublish or AfterUpdate.
func AfterApprove[T any](fn func(ctx context.Context, p T, r Review) error, models ...Model) {
	reviewed("AfterApprove", HookAfterApprove, fn, models)
}

// AfterSendBack runs when a reviewer returns a page to its author.
func AfterSendBack[T any](fn func(ctx context.Context, p T, r Review) error, models ...Model) {
	reviewed("AfterSendBack", HookAfterSendBack, fn, models)
}

func reviewed[T any](name string, event HookType, fn func(context.Context, T, Review) error, models []Model) {
	on(name, event, models, func(ctx context.Context, p T, more []any) error { return fn(ctx, p, more[0].(Review)) })
}

func generic[T any](name string, event HookType, fn func(context.Context, T) error, models []Model) {
	on(name, event, models, func(ctx context.Context, m T, _ []any) error { return fn(ctx, m) })
}

// on registers a handler for one event. more is what Fire got behind the model.
func on[T any](name string, event HookType, models []Model, call func(ctx context.Context, m T, more []any) error) {
	arg := reflect.TypeFor[T]()
	requireModel(name, arg)
	wanted := narrow(name, arg, models)
	mu.Lock()
	defer mu.Unlock()
	registry[event] = append(registry[event], &handler{
		call: func(ctx context.Context, model any, more []any) error {
			if m, ok := subjectArgument[T](model); ok && wanted(model) {
				return call(ctx, m, more)
			}
			return nil
		},
		takes: func(model any) bool {
			_, isWhole := model.(T)
			return isWhole && wanted(model)
		},
		hears: func(model any) bool {
			_, ok := subjectArgument[T](model)
			return ok && wanted(model)
		},
	})
}
