package page

import (
	"context"

	"github.com/gotailhq/gotail/core/hooks"
)

// The page store reports its own lifecycle here, and the hooks package runs
// whatever an application registered for it. Firing from the store rather than
// from the editor means every writer fires them — a script that moves pages, a
// future importer — and not only the admin.

// RunBeforeSave executes the before_page_save hooks; returns an error if a hook
// refused the save.
func RunBeforeSave(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookBeforeSave, p)
}

// RunAfterSave executes after_page_save hooks.
func RunAfterSave(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterSave, p)
}

// RunAfterPublish executes after_page_publish hooks.
func RunAfterPublish(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterPublish, p)
}

// RunAfterUnpublish executes after_page_unpublish hooks. Taking a page offline is
// its own event rather than a save: it changes nothing about the content, but it
// does change the page, so anything mirroring one — a search index, a cache — has
// to hear about it.
func RunAfterUnpublish(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterUnpublish, p)
}

// RunAfterMove executes after_page_move hooks, with the URL the page left behind.
func RunAfterMove(ctx context.Context, p PageInterface, from, to string) error {
	return hooks.Fire(ctx, hooks.HookAfterMove, p, from, to)
}

// RunAfterDelete executes after_page_delete hooks.
func RunAfterDelete(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterDelete, p)
}
