package hooks

import (
	"context"
	"log"
	"reflect"
	"sync"
)

// Model is a model an event can be about: a page type, a snippet, a setting, an
// image, a document or an account. It is any because this package imports none of
// them.
type Model = any

// entry is one typed handler: whether an event is meant for it, and how to call it.
type entry struct {
	match func(args []any) bool
	call  func(ctx context.Context, args []any) error
}

var (
	typedMu sync.Mutex
	typed   = map[HookType][]entry{}
)

// file records one handler under a hook type, and installs the fan-out the first
// time that type is used.
func file(hookType HookType, e entry) {
	typedMu.Lock()
	defer typedMu.Unlock()
	if _, seen := typed[hookType]; !seen {
		registerHook(hookType, func(ctx context.Context, args ...any) error {
			return fanOut(ctx, hookType, args)
		})
	}
	typed[hookType] = append(typed[hookType], e)
}

// fanOut runs the typed handlers for one hook type, in registration order.
func fanOut(ctx context.Context, hookType HookType, args []any) error {
	typedMu.Lock()
	list := append([]entry(nil), typed[hookType]...)
	typedMu.Unlock()

	for _, e := range list {
		if !e.match(args) {
			continue
		}
		err := e.call(ctx, args)
		if err == nil {
			continue
		}
		if refusable(hookType) {
			return err
		}
		// The write has already happened, so the error cannot refuse it.
		log.Printf("hooks: %s: %v", hookType, err)
	}
	return nil
}

// refusable reports whether an error from hookType stops the operation.
func refusable(hookType HookType) bool { return hookType == HookBeforeSave }

// contentTyper and tableNamer recognise GoTail's models without importing their
// packages: a page has a content type, everything else a table name.
type contentTyper interface{ ContentType() string }
type tableNamer interface{ TableName() string }

var (
	contentTyperType = reflect.TypeOf((*contentTyper)(nil)).Elem()
	tableNamerType   = reflect.TypeOf((*tableNamer)(nil)).Elem()
)

// identify returns the content type of a page, or the table of anything else.
func identify(v any) string {
	switch m := v.(type) {
	case contentTyper:
		return m.ContentType()
	case tableNamer:
		return m.TableName()
	}
	return ""
}

// subjectType answers the type of a handler's subject argument.
func subjectType(fn any) reflect.Type { return reflect.TypeOf(fn).In(1) }

// subjectArgument returns an event's subject as the type the handler declared, or its
// base page if the handler asked for that. GetBasePage is called by name because
// core/page imports this package.
func subjectArgument[T any](subject any) (T, bool) {
	var zero T
	if v, ok := subject.(T); ok {
		return v, true
	}
	if subject == nil {
		return zero, false
	}
	if m := reflect.ValueOf(subject).MethodByName("GetBasePage"); m.IsValid() && m.Type().NumIn() == 0 {
		if out := m.Call(nil); len(out) == 1 {
			if v, ok := out[0].Interface().(T); ok {
				return v, true
			}
		}
	}
	return zero, false
}

// requireModel panics if a handler's argument is not one of GoTail's models. A
// receiver declared any accepts them all.
func requireModel(name string, arg reflect.Type) {
	if arg.Kind() == reflect.Interface && arg.NumMethod() == 0 {
		return
	}
	if arg.Implements(contentTyperType) || arg.Implements(tableNamerType) ||
		hasField(arg, "ContentType") || hasField(arg, "TableName") {
		return
	}
	panic("hooks: a handler for " + name + " receives " + arg.String() + ", which is not one of the framework's models")
}

func hasField(t reflect.Type, name string) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	_, ok := t.FieldByName(name)
	return ok
}

// typeIdentity returns what a handler's argument type stands for, or "" if it is an
// interface or the base page, which stand for more than one type.
func typeIdentity(arg reflect.Type) string {
	if arg.Kind() == reflect.Interface {
		return ""
	}
	var v any
	if arg.Kind() == reflect.Pointer {
		v = reflect.New(arg.Elem()).Interface()
	} else {
		v = reflect.Zero(arg).Interface()
	}
	// The base page has a ContentType field, not a method. Check the field before the
	// table name, or a base page handler would be narrowed to the table.
	if ct, ok := v.(contentTyper); ok {
		return ct.ContentType()
	}
	if hasField(arg, "ContentType") {
		return ""
	}
	if tn, ok := v.(tableNamer); ok {
		return tn.TableName()
	}
	return ""
}

// narrow returns which models reach a handler: the ones it names, the single type its
// argument declares, or all of them. It panics if the two exclude each other.
func narrow(name string, arg reflect.Type, models []Model) func(any) bool {
	wanted := map[string]bool{}
	for _, m := range models {
		id := identify(m)
		if id == "" {
			continue
		}
		refuseUnholdable(name, arg, m, id)
		wanted[id] = true
	}
	if own := typeIdentity(arg); own != "" {
		if len(wanted) > 0 && !wanted[own] {
			panic("hooks: a handler for " + name + " is typed " + arg.String() + ", so it can never be called for the models it names")
		}
		wanted[own] = true
	}
	if len(wanted) == 0 {
		return func(any) bool { return true }
	}
	return func(subject any) bool { return wanted[identify(subject)] }
}

// refuseUnholdable panics if the handler's argument cannot hold a model it names. An
// interface argument is not checked, so that one handler can take several kinds.
func refuseUnholdable(name string, arg reflect.Type, model Model, id string) {
	if arg.Kind() == reflect.Interface || holdable(arg, model) {
		return
	}
	panic("hooks: a handler for " + name + " receives " + arg.String() +
		", which cannot hold the model it names: " + id)
}

// holdable reports whether a handler declaring arg can receive model, directly or as
// its base page.
func holdable(arg reflect.Type, model Model) bool {
	t := reflect.TypeOf(model)
	if t == nil || t.AssignableTo(arg) {
		return t != nil
	}
	base, ok := t.MethodByName("GetBasePage")
	return ok && base.Type.NumIn() == 1 && base.Type.NumOut() == 1 &&
		base.Type.Out(0).AssignableTo(arg)
}
