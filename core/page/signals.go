package page

import (
	"context"

	"github.com/gotailhq/gotail/core/hooks"
)

// Page signals are thin wrappers around the global hook registry.
// A registered handler may abort the surrounding
// operation by returning a non-nil error.
//
// Handlers receive (*BasePage) as their first argument.

// RunBeforeSave executes before_page_save hooks; returns an error if a hook
// aborted the save.
func RunBeforeSave(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookBeforePageSave, p) }

// RunAfterSave executes after_page_save hooks.
func RunAfterSave(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookAfterPageSave, p) }

// RunBeforePublish executes before_page_publish hooks.
func RunBeforePublish(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookBeforePagePublish, p) }

// RunAfterPublish executes after_page_publish hooks.
func RunAfterPublish(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookAfterPagePublish, p) }

// RunAfterUnpublish executes after_page_unpublish hooks. Taking a page offline
// is its own event rather than a save: it changes nothing about the content, but
// it does change the page, so anything that mirrors a page — a search index, a
// cache — has to hear about it.
func RunAfterUnpublish(ctx context.Context, p *BasePage) error {
	return runHooks(ctx, hooks.HookAfterPageUnpublish, p)
}

// RunBeforeDelete executes before_page_delete hooks.
func RunBeforeDelete(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookBeforePageDelete, p) }

// RunAfterDelete executes after_page_delete hooks.
func RunAfterDelete(ctx context.Context, p *BasePage) error { return runHooks(ctx, hooks.HookAfterPageDelete, p) }

func runHooks(ctx context.Context, ht hooks.HookType, p *BasePage) error {
	for _, res := range hooks.ExecuteHooks(ctx, ht, p) {
		if err, ok := res.(error); ok && err != nil {
			return err
		}
	}
	return nil
}
