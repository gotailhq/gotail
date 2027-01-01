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
	"runtime/debug"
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
	HookAfterUpdate    HookType = "after_update"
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

type handler struct {
	// call passes an event on, if the handler is meant for it.
	call func(ctx context.Context, model any, more []any) error
	// takes reports whether the handler gets the model as it is, and not only its base page.
	takes func(model any) bool
	// hears reports whether it gets the model or its base.
	hears func(model any) bool
}

var (
	mu       sync.RWMutex
	registry = map[HookType][]*handler{}
)

// deepest is how often a handler may save something whose handlers save something, and so on: a page may do so with the one above it. Only
// one that makes something new every time would never end, see working.go.
const deepest = 1000

type inside struct{} // the key of how deep it is

// Detached is a context for what has happened: everybody has to hear of it, also when the visitor who has caused it leaves. It still ends in
// time, for a signal that hangs.
func Detached(ctx context.Context) (detached context.Context, stop func()) {
	until, isLimited := ctx.Deadline()
	detached = context.WithoutCancel(ctx)
	if isLimited {
		return context.WithDeadline(detached, until)
	}
	return detached, func() {}
}

// Fire runs the handlers of hookType in order. GoTail calls it, applications never do.
// more is what the event has besides its model, such as the old and the new URL of a page
// that was moved. Only an error from a BeforeSave handler is returned, as a Refusal.
func Fire(ctx context.Context, hookType HookType, model any, more ...any) error {
	if hookType != HookBeforeSave {
		detached, stop := Detached(ctx)
		defer stop()
		ctx = detached
	}
	goroutine, of := goroutineOf(ctx), thingOf(model)
	deep, _ := ctx.Value(inside{}).(int)
	if deep = max(deep, depth(goroutine)); deep >= deepest {
		err := fmt.Errorf("the handlers of %s save %T, which calls them again, and so on. "+
			"They are left out after %d times", hookType, model, deepest)
		if hookType == HookBeforeSave {
			return err
		}
		logs.Default().Error("gotail hooks: " + err.Error())
		return nil
	}
	ctx = context.WithValue(ctx, inside{}, deep+1)
	mu.RLock()
	handlers := slices.Clone(registry[hookType])
	mu.RUnlock()
	for _, handle := range handlers {
		end, isNew := handle.begin(goroutine, of)
		if !isNew {
			continue
		}
		err := handle.run(ctx, hookType, model, more)
		end()
		if err != nil && hookType == HookBeforeSave {
			return err
		}
		if err != nil {
			logs.Default().Error(fmt.Sprintf("gotail hooks: a handler of %s failed: %v", hookType, err))
		}
	}
	return nil
}

// Wants reports whether a handler of hookType gets a model like this one with all of its fields, and not only its base page.
// GoTail asks before it reads thousands of pages for nobody, applications never do.
func Wants(hookType HookType, model any) bool {
	mu.RLock()
	defer mu.RUnlock()
	return slices.ContainsFunc(registry[hookType], func(h *handler) bool { return h.takes(model) })
}

// Hears reports whether there is a handler of hookType for a model like this one.
func Hears(hookType HookType, model any) bool {
	mu.RLock()
	defer mu.RUnlock()
	return slices.ContainsFunc(registry[hookType], func(h *handler) bool { return h.hears(model) })
}

// run makes an error of a panic: the write has happened, and the other handlers have to hear of it.
// A broken BeforeSave refuses the save, but has no text for the editor.
func (handle *handler) run(ctx context.Context, hookType HookType, model any, more []any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	err = handle.call(ctx, model, more)
	if err != nil && hookType == HookBeforeSave {
		err = &Refusal{Err: err}
	}
	return err
}

// Reset removes every registered handler. For tests.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[HookType][]*handler{}
}
