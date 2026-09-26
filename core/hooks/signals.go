package hooks

import "context"

// BeforeSave runs before a model is written — a page draft, a snippet, a setting,
// an image, a document, an account — and can refuse the write: the error goes back
// to the editor as the reason the save failed. It is the only hook that can refuse
// anything.
func BeforeSave[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("BeforeSave", HookBeforeSave, fn, models)
}

// AfterSave runs after a model has been written. Creating and updating are the same
// event: both wrote the row.
func AfterSave[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("AfterSave", HookAfterSave, fn, models)
}

// AfterDelete runs after a model has been deleted, with it as it was just before it
// went: a handler cannot read it back afterwards.
func AfterDelete[T any](fn func(ctx context.Context, m T) error, models ...Model) {
	generic("AfterDelete", HookAfterDelete, fn, models)
}

// AfterPublish runs after a page has gone live. Publishing a page that has unsaved
// edits saves them first, so BeforeSave and AfterSave run too.
func AfterPublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterPublish", HookAfterPublish, fn, models)
}

// AfterUnpublish runs after a page has been taken offline. Unpublishing is not a
// save — it changes nothing about the content — but it does change the page, so
// anything mirroring one, a search index or a cache, has to hear about it.
func AfterUnpublish[T any](fn func(ctx context.Context, p T) error, models ...Model) {
	generic("AfterUnpublish", HookAfterUnpublish, fn, models)
}

// AfterMove runs after a page has moved, and receives the URL it left behind as
// well: the address that stopped working is the part worth reacting to.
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
