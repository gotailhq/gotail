// Package hooks runs your own code when content changes: a page goes live, a
// snippet is saved, an image is uploaded.
//
// Register handlers next to the rest of your configuration, before Setup:
//
//	hooks.AfterPublish(refreshSitemap, &models.ArticlePage{}, &models.HomePage{})
//	hooks.BeforeSave(requireSummary, &models.ArticlePage{})
//
//	// The first argument is what the handler receives: the base page carries the
//	// fields every page has, and a page type carries its own.
//	func refreshSitemap(ctx context.Context, p *page.BasePage) error
//	func requireSummary(ctx context.Context, p *models.ArticlePage) error
//
// A handler's first argument is the type it receives: *page.BasePage for the
// fields every page has, one of your page types for its own, or the family's
// interface for its methods. The models after the handler limit which types reach
// it, and naming none means every type of that family — or, when the handler
// names a type of its own, that type alone. A handler that could never be called
// as written is refused while the app starts, rather than never being called.
//
// The two work together, so a receiver and the models it names have to agree. A
// receiver declared any can hold any of them, which is how one handler listens to
// several families at once:
//
//	hooks.AfterSave(audit, &models.ArticlePage{}, &models.AuthorSnippet{})
//	func audit(ctx context.Context, m any) error
//
// A receiver of a concrete type can only hold that type, so naming a model it
// cannot hold — a snippet for a page-typed receiver — is refused while the app
// starts instead of quietly never running.
//
// Handlers run in the order they were registered. An error from a hook that runs
// before a write — the Before hooks — refuses the operation and goes back to the
// editor. An error from any other hook is reported in the log, because the write
// it belongs to has already happened.
package hooks

import (
	"context"
	"fmt"
	"sync"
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
)

// Handler is what a hook runs: it receives the event's arguments — the page, the
// snippet, the image — and may return an error. A non-nil error from a Saving
// hook refuses the write it belongs to; see Fire for the rest.
type Handler func(ctx context.Context, args ...any) error

var (
	mu       sync.RWMutex
	registry = map[HookType][]Handler{}
)

// registerHook adds fn to the handlers run for hookType, in registration order.
// The typed hooks above are the only caller, which is why this is not exported.
func registerHook(hookType HookType, fn Handler) {
	if fn == nil {
		panic("hooks: cannot register a nil handler")
	}
	mu.Lock()
	defer mu.Unlock()
	registry[hookType] = append(registry[hookType], fn)
}

// Fire runs every handler registered for hookType, in order, and stops at the
// first error. It is what the code that fires events calls — the page store, the
// media store, the admin — and applications never do.
//
// For the hooks that run before a write, the error is a refusal and belongs to
// the caller's operation. For the rest, whose write has already happened, the
// typed layer reports the error instead of returning it: see fanOut.
func Fire(ctx context.Context, hookType HookType, args ...any) error {
	mu.RLock()
	handlers := append([]Handler(nil), registry[hookType]...)
	mu.RUnlock()

	for i, h := range handlers {
		if err := h(ctx, args...); err != nil {
			return fmt.Errorf("%s (handler %d): %w", hookType, i, err)
		}
	}
	return nil
}

// RegisteredCount reports how many handlers a hook type has. For tests.
func RegisteredCount(hookType HookType) int {
	mu.RLock()
	defer mu.RUnlock()
	return len(registry[hookType])
}

// Reset clears the registry, and with it the typed handlers filed against it: a
// hook type with no handlers left has to install its fan-out again when the next
// one is registered. For tests.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[HookType][]Handler{}

	typedMu.Lock()
	defer typedMu.Unlock()
	typed = map[HookType][]entry{}
}
