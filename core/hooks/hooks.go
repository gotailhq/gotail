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

// Handler is what a hook runs. It receives the event's arguments, such as the page
// or the snippet.
type Handler func(ctx context.Context, args ...any) error

var (
	mu       sync.RWMutex
	registry = map[HookType][]Handler{}
)

// registerHook adds fn to the handlers run for hookType, in registration order.
func registerHook(hookType HookType, fn Handler) {
	if fn == nil {
		panic("hooks: cannot register a nil handler")
	}
	mu.Lock()
	defer mu.Unlock()
	registry[hookType] = append(registry[hookType], fn)
}

// Fire runs the handlers of hookType in order. GoTail calls it, applications never
// do. Only an error from a BeforeSave handler is returned; the others are logged.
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

// RegisteredCount returns 1 if a hook type has handlers and 0 if not. For tests.
func RegisteredCount(hookType HookType) int {
	mu.RLock()
	defer mu.RUnlock()
	return len(registry[hookType])
}

// Reset removes every registered handler. For tests.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[HookType][]Handler{}

	typedMu.Lock()
	defer typedMu.Unlock()
	typed = map[HookType][]entry{}
}
