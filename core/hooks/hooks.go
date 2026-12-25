// Package hooks runs your own code when content changes: a page goes live, a
// snippet is saved, an image is uploaded.
//
// Register handlers next to the rest of your configuration, before Setup:
//
//	hooks.AfterPublish(refreshSitemap, &models.ArticlePage{}, &models.HomePage{})
//	hooks.BeforeSave(requireSummary, &models.ArticlePage{})
//
//	func refreshSitemap(ctx context.Context, p *page.BasePage) error
//	func requireSummary(ctx context.Context, p *models.ArticlePage) error
//
// A handler's argument is a pointer to one of your models for that type alone,
// *page.BasePage for any page, or any for models of several kinds. The models named
// after the handler limit which types reach it.
//
// Handlers run in the order they were registered. An error from BeforeSave refuses
// the write and goes back to the editor. An error from any other hook is logged,
// because the write has already happened.
package hooks

import (
	"context"
	"slices"
	"sync"

	"gotail.org/internal/logs"
)

// HookType identifies a point in the CMS lifecycle.
type HookType string

const (
	HookBeforeSave     HookType = "before_save"
	HookAfterSave      HookType = "after_save"
	HookAfterDelete    HookType = "after_delete"
	HookAfterPublish   HookType = "after_publish"
	HookAfterUnpublish HookType = "after_unpublish"
	HookAfterMove      HookType = "after_move"
	HookAfterSubmit    HookType = "after_submit"
	HookAfterApprove   HookType = "after_approve"
	HookAfterSendBack  HookType = "after_send_back"
)

// Refusal is the error of a BeforeSave handler. Its text goes to the editor.
type Refusal struct{ Err error }

func (r *Refusal) Error() string { return r.Err.Error() }
func (r *Refusal) Unwrap() error { return r.Err }

// handler passes an event on, if it is meant for it.
type handler func(ctx context.Context, model any, more []any) error

var (
	mu       sync.RWMutex
	registry = map[HookType][]handler{}
)

// Fire runs the handlers of hookType in order. GoTail calls it, applications never do.
// more is what the event has besides its model, such as the old and the new URL of a page
// that was moved. Only an error from a BeforeSave handler is returned, as a Refusal.
func Fire(ctx context.Context, hookType HookType, model any, more ...any) error {
	mu.RLock()
	handlers := slices.Clone(registry[hookType])
	mu.RUnlock()
	for _, handle := range handlers {
		err := handle(ctx, model, more)
		if err != nil && hookType == HookBeforeSave {
			return &Refusal{Err: err}
		}
		if err != nil {
			logs.Default().Error("gotail hooks: a handler failed", "hook", hookType, "error", err)
		}
	}
	return nil
}

// Reset removes every registered handler. For tests.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[HookType][]handler{}
}
