package hooks

import (
	"context"
	"log"
	"reflect"
	"sync"
)

// Model is a model an event can be reported about: a page type, a snippet, a
// setting, an image, a document, an account. It is any on purpose — this package
// imports none of them — and naming a model a handler could never be handed is
// refused while the app starts. A handler declaring its receiver as any or as an
// interface may name models of different kinds; one declaring a concrete page,
// snippet or record type may only name models that type can hold.
type Model = any

// entry is one typed handler, reduced to the two things the registry needs:
// whether an event's arguments are meant for it, and how to call it.
type entry struct {
	match func(args []any) bool
	call  func(ctx context.Context, args []any) error
}

var (
	typedMu sync.Mutex
	typed   = map[HookType][]entry{}
)

// file records one handler under a hook type, installing the fan-out that the
// registry calls the first time a hook type is used.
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
		// The write this hook reports has already happened, so a handler that fails
		// cannot undo it: report the failure rather than pass it on as a refusal it
		// is not.
		log.Printf("hooks: %s: %v", hookType, err)
	}
	return nil
}

// refusable reports whether an error from hookType stops the operation it belongs
// to: only the hook that runs before a write can.
func refusable(hookType HookType) bool { return hookType == HookBeforeSave }

// contentTyper and tableNamer are the two shapes the framework's models come in: a
// page answers with its content type, everything else names its table. Declaring
// them here is what lets this package recognise a model without importing the
// packages that declare them.
type contentTyper interface{ ContentType() string }
type tableNamer interface{ TableName() string }

var (
	contentTyperType = reflect.TypeOf((*contentTyper)(nil)).Elem()
	tableNamerType   = reflect.TypeOf((*tableNamer)(nil)).Elem()
)

// identify answers what a model is: the content type of a page, the table of
// anything else. Handlers are narrowed with it, and so is a handler's own argument.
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

// subjectArgument pulls an event's subject out of its arguments as the handler
// declared it. A handler that asked for the base page receives it: the page it was
// called about is of a type the handler never named, and the base page is what every
// page has in common. The method is called by name, because this package does not
// import the one that declares the types.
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

// requireModel refuses a handler that could never be called: it has to be able to
// receive one of the framework's models. A receiver declared any is the one that
// holds all of them — it is how an application listens to every family at once.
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

// typeIdentity answers what a handler's argument type stands for, and "" when it
// stands for everything the event can hand over: an interface, or the base page,
// which names no single page type.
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
	// A page type answers with its own content type. The base page has the field
	// every page shares rather than an answer, so it stands for every page type —
	// which is why the field is checked before the table name.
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

// narrow decides which models reach a handler: the ones it names, or the single
// type its argument declares, or everything the event reports. A handler that could
// never be called as written is refused here, while the app is starting.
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

// refuseUnholdable refuses a named model the handler's argument cannot hold: a
// handler typed to a page type carries no snippet, and naming one is a registration
// that would never run.
//
// It only judges a receiver that can hold one kind of thing. An argument declared
// any — or as any interface, which is the same promise — is taken at its word: the
// model names then decide what the handler hears, which is how an application
// deliberately listens to several families at once.
func refuseUnholdable(name string, arg reflect.Type, model Model, id string) {
	if arg.Kind() == reflect.Interface || holdable(arg, model) {
		return
	}
	panic("hooks: a handler for " + name + " receives " + arg.String() +
		", which cannot hold the model it names: " + id)
}

// holdable reports whether a handler declaring arg can receive model: directly, or
// as the shared base page every page type answers with.
func holdable(arg reflect.Type, model Model) bool {
	t := reflect.TypeOf(model)
	if t == nil || t.AssignableTo(arg) {
		return t != nil
	}
	// A handler typed to the base page holds any page type: GetBasePage is what it
	// asks for, and a snippet has none.
	base, ok := t.MethodByName("GetBasePage")
	return ok && base.Type.NumIn() == 1 && base.Type.NumOut() == 1 &&
		base.Type.Out(0).AssignableTo(arg)
}
