package page

import (
	"context"

	"github.com/gotailhq/gotail/core/hooks"
)

// RunBeforeSave runs the before_save hooks. An error refuses the save.
func RunBeforeSave(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookBeforeSave, p)
}

// RunAfterSave runs the after_save hooks.
func RunAfterSave(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterSave, p)
}

// RunAfterPublish runs the after_publish hooks.
func RunAfterPublish(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterPublish, p)
}

// RunAfterUnpublish runs the after_unpublish hooks.
func RunAfterUnpublish(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterUnpublish, p)
}

// RunAfterMove runs the after_move hooks with the page's old and new URL.
func RunAfterMove(ctx context.Context, p PageInterface, from, to string) error {
	return hooks.Fire(ctx, hooks.HookAfterMove, p, from, to)
}

// RunAfterDelete runs the after_delete hooks.
func RunAfterDelete(ctx context.Context, p PageInterface) error {
	return hooks.Fire(ctx, hooks.HookAfterDelete, p)
}
