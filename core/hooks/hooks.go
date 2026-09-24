// Package hooks implements an event hook system.
//
// Plugins and applications register handlers at well-known points of the
// CMS lifecycle. Handlers are executed in registration order; a handler may
// abort an operation by returning a non-nil error as its first result.
package hooks

import (
	"context"
	"fmt"
	"sync"
)

// HookType identifies a hook point in the CMS lifecycle.
type HookType string

const (
	HookBeforePageSave      HookType = "before_page_save"
	HookAfterPageSave       HookType = "after_page_save"
	HookBeforePagePublish   HookType = "before_page_publish"
	HookAfterPagePublish    HookType = "after_page_publish"
	HookBeforePageUnpublish HookType = "before_page_unpublish"
	HookAfterPageUnpublish  HookType = "after_page_unpublish"
	HookBeforePageDelete    HookType = "before_page_delete"
	HookAfterPageDelete     HookType = "after_page_delete"
	HookConstructPageMenu   HookType = "construct_page_menu"
	HookRegisterAdminURL    HookType = "register_admin_url"
	HookRegisterAdminMenu   HookType = "register_admin_menu"
	HookRegisterSettings    HookType = "register_settings"
)

// Handler is a hook handler. It receives the hook context and the arguments
// relevant to the hook point (for page hooks, a *page.BasePage).
type Handler func(ctx context.Context, args ...any) any

var (
	mu       sync.RWMutex
	registry = map[HookType][]Handler{}
)

// RegisterHook adds fn to the global hook registry for hookType.
// Registration order is preserved when hooks are executed.
func RegisterHook(hookType HookType, fn Handler) {
	if fn == nil {
		panic("hooks: cannot register nil handler")
	}
	mu.Lock()
	defer mu.Unlock()
	registry[hookType] = append(registry[hookType], fn)
}

// ExecuteHooks runs all handlers registered for hookType in registration
// order and returns their results. Execution stops at the first handler that
// returns a non-nil error (returned as the only result), so callers can
// abort the operation that triggered the hooks.
func ExecuteHooks(ctx context.Context, hookType HookType, args ...any) []any {
	mu.RLock()
	handlers := append([]Handler(nil), registry[hookType]...)
	mu.RUnlock()

	results := make([]any, 0, len(handlers))
	for i, h := range handlers {
		res := h(ctx, args...)
		if err, ok := res.(error); ok && err != nil {
			return []any{fmt.Errorf("hooks: hook %q handler %d aborted operation: %w", hookType, i, err)}
		}
		results = append(results, res)
	}
	return results
}

// RegisteredCount returns how many handlers are registered for hookType.
func RegisteredCount(hookType HookType) int {
	mu.RLock()
	defer mu.RUnlock()
	return len(registry[hookType])
}

// Reset clears the global registry. Intended for tests.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[HookType][]Handler{}
}
