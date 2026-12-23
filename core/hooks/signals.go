package hooks

import "context"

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

// AfterPublish runs after a page has gone live.
func AfterPublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterPublish", HookAfterPublish, fn, models)
}

// AfterUnpublish runs after a page has been taken offline.
func AfterUnpublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterUnpublish", HookAfterUnpublish, fn, models)
}

// AfterMove runs after a page's URL has changed, by a move or a new slug, with the old
// and the new URL. It does not run for the pages below it.
func AfterMove[T any](fn func(ctx context.Context, p T, from, to string) error, models ...Model) {
	name, arg := "AfterMove", subjectType(fn)
	requireModel(name, arg)
	narrowed := narrow(name, arg, models)
	file(HookAfterMove, entry{
		match: func(args []any) bool { return len(args) > 0 && narrowed(args[0]) },
		call: func(ctx context.Context, args []any) error {
			if len(args) < 3 {
				return nil
			}
			p, ok := subjectArgument[T](args[0])
			if !ok {
				return nil
			}
			from, _ := args[1].(string)
			to, _ := args[2].(string)
			return fn(ctx, p, from, to)
		},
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

// AfterApprove runs when a reviewer has approved a page, after AfterPublish.
func AfterApprove[T any](fn func(ctx context.Context, p T, r Review) error, models ...Model) {
	reviewed("AfterApprove", HookAfterApprove, fn, models)
}

// AfterSendBack runs when a reviewer returns a page to its author.
func AfterSendBack[T any](fn func(ctx context.Context, p T, r Review) error, models ...Model) {
	reviewed("AfterSendBack", HookAfterSendBack, fn, models)
}

func reviewed[T any](name string, hookType HookType, fn func(context.Context, T, Review) error, models []Model) {
	arg := subjectType(fn)
	requireModel(name, arg)
	narrowed := narrow(name, arg, models)
	file(hookType, entry{
		match: func(args []any) bool { return len(args) > 1 && narrowed(args[0]) },
		call: func(ctx context.Context, args []any) error {
			p, ok := subjectArgument[T](args[0])
			review, known := args[1].(Review)
			if !ok || !known {
				return nil
			}
			return fn(ctx, p, review)
		},
	})
}

// generic files one handler for one event.
func generic[T any](name string, hookType HookType, fn func(context.Context, T) error, models []Model) {
	arg := subjectType(fn)
	requireModel(name, arg)
	narrowed := narrow(name, arg, models)
	file(hookType, entry{
		match: func(args []any) bool { return len(args) > 0 && narrowed(args[0]) },
		call: func(ctx context.Context, args []any) error {
			if len(args) == 0 {
				return nil
			}
			m, ok := subjectArgument[T](args[0])
			if !ok {
				return nil
			}
			return fn(ctx, m)
		},
	})
}
