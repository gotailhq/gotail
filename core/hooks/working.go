package hooks

import (
	"bytes"
	"context"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
)

// A handler may save the very thing that it was called for. It is not called for that again, or this would never end. Everybody else hears
// of it: the search, the other handlers, and the same one when somebody else saves the thing at this moment.

// work is one call of a handler that is not over yet.
type work struct {
	handler *handler
	of      thing
}

// thing is what a handler was called for: the kind of a model and its ID, or the model itself as long as that has none.
type thing struct {
	kind string
	id   any
}

// working has the calls that are not over yet, by the goroutine that they run on. Only that tells whether one save belongs to another: the
// project has nothing to pass on.
var working = struct {
	sync.Mutex
	on map[uint64][]work
}{on: map[uint64][]work{}}

func thingOf(model any) thing {
	v := reflect.ValueOf(model)
	t := thing{identify(model), model}
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		t.id = nil // nobody can compare it
		return t
	}
	v = v.Elem()
	f, ok := v.Type().FieldByName("ID")
	if !ok {
		return t
	}
	if id, err := v.FieldByIndexErr(f.Index); err == nil && !id.IsZero() && id.Comparable() {
		t.id = id.Interface()
	}
	return t
}

// begin notes a call, unless the handler is at work on the same thing already. depth is how many others this one is a part of.
func (h *handler) begin(goroutine uint64, of thing) (end func(), isNew bool) {
	working.Lock()
	defer working.Unlock()
	isThis := func(w work) bool { return w == work{h, of} }
	if slices.ContainsFunc(working.on[goroutine], isThis) {
		return nil, false
	}
	working.on[goroutine] = append(working.on[goroutine], work{h, of})
	return func() {
		working.Lock()
		defer working.Unlock()
		// Only its own: a handler may have begun another goroutine with its context, which goes on when it is over itself.
		if working.on[goroutine] = slices.DeleteFunc(working.on[goroutine], isThis); len(working.on[goroutine]) == 0 {
			delete(working.on, goroutine)
		}
	}, true
}

// depth is how many calls on this goroutine are not over yet.
func depth(goroutine uint64) int {
	working.Lock()
	defer working.Unlock()
	return len(working.on[goroutine])
}

type runsOn struct{} // the key of the goroutine in a context

// Many is for whoever calls Fire for a lot of things: it asks for the goroutine only once, which takes some microseconds.
func Many(ctx context.Context) context.Context {
	return context.WithValue(ctx, runsOn{}, thisGoroutine())
}

func goroutineOf(ctx context.Context) uint64 {
	if id, ok := ctx.Value(runsOn{}).(uint64); ok {
		return id
	}
	return thisGoroutine()
}

// thisGoroutine is the number of the goroutine. Go writes it at the top of every stack, and has no other way to ask for it.
func thisGoroutine() (id uint64) {
	var top [64]byte
	words := bytes.Fields(top[:runtime.Stack(top[:], false)])
	if len(words) > 1 {
		id, _ = strconv.ParseUint(string(words[1]), 10, 64)
	}
	return id
}
