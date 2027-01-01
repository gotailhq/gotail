package hooks

import (
	"reflect"
	"slices"
	"sync"
)

// Model is a model an event can be about: a page type, a snippet, a setting, an
// image, a document or an account. It is any because this package imports none of
// them.
type Model = any

// contentTyper and tableNamer recognise GoTail's models without importing their
// packages: a page has a content type, everything else a table name.
type contentTyper interface{ ContentType() string }
type tableNamer interface{ TableName() string }

var (
	contentTyperType = reflect.TypeFor[contentTyper]()
	tableNamerType   = reflect.TypeFor[tableNamer]()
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

// subjectArgument returns an event's subject as the type the handler declared, or its
// base if the handler asked for that.
func subjectArgument[T any](subject any) (T, bool) {
	v, ok := subject.(T)
	if !ok {
		v, ok = baseOf(subject).(T)
	}
	return v, ok
}

// baseOf returns what a model of the project embeds: the base page, the image, the document or the account, or nil. Its
// methods are called by name because those packages import this one.
func baseOf(subject any) any {
	if subject == nil {
		return nil
	}
	for _, name := range baseMethods {
		m := reflect.ValueOf(subject).MethodByName(name)
		if m.IsValid() && m.Type().NumIn() == 0 && m.Type().NumOut() == 1 && embeds(subject, m.Type().Out(0)) {
			return m.Call(nil)[0].Interface()
		}
	}
	return nil
}

var baseMethods = []string{"GetBasePage", "Base"}

var embedded sync.Map // [2]reflect.Type -> bool, because every event asks for each handler

// embeds reports whether base points to a part of model. A project can have a method Base that means something else.
func embeds(model any, base reflect.Type) bool {
	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if known, ok := embedded.Load([2]reflect.Type{t, base}); ok {
		return known.(bool)
	}
	is := t.Kind() == reflect.Struct && slices.ContainsFunc(reflect.VisibleFields(t), func(f reflect.StructField) bool {
		return f.Anonymous && (f.Type == base || reflect.PointerTo(f.Type) == base)
	})
	embedded.Store([2]reflect.Type{t, base}, is)
	return is
}

// requireModel panics if a handler's argument is not one of GoTail's models. A
// receiver declared any accepts them all.
func requireModel(name string, arg reflect.Type) {
	if arg.Kind() == reflect.Struct {
		panic("hooks: a handler for " + name + " takes " + arg.String() + " by value, and would never be called: take *" + arg.String())
	}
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
// argument declares, or all of them.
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
	if len(wanted) > 0 {
		return func(subject any) bool { return wanted[identify(subject)] }
	}
	own := typeIdentity(arg)
	return func(subject any) bool {
		return own == "" || own == identify(subject) || own == identify(baseOf(subject))
	}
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
// its base.
func holdable(arg reflect.Type, model Model) bool {
	t := reflect.TypeOf(model)
	if t == nil || t.AssignableTo(arg) {
		return t != nil
	}
	return slices.ContainsFunc(baseMethods, func(name string) bool {
		base, ok := t.MethodByName(name)
		return ok && base.Type.NumIn() == 1 && base.Type.NumOut() == 1 && base.Type.Out(0).AssignableTo(arg)
	})
}
