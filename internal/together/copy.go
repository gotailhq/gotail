package together

import (
	"reflect"
	"strings"
	"sync"
	"time"
)

// CanCopy reports whether nothing is shared after Copy. A type can keep a map or a pointer in a
// field that is not exported, and nobody else can copy that.
func CanCopy(t reflect.Type) bool {
	if known, ok := copyable.Load(t); ok {
		return known.(bool)
	}
	can := canCopy(t, map[reflect.Type]bool{})
	copyable.Store(t, can)
	return can
}

var copyable sync.Map // reflect.Type -> bool

func canCopy(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] || t == reflect.TypeFor[time.Time]() {
		return true
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return false
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return canCopy(t.Elem(), seen)
	case reflect.Map:
		return canCopy(t.Key(), seen) && canCopy(t.Elem(), seen)
	case reflect.Struct:
		own := strings.HasPrefix(t.PkgPath(), "gotail.org/core/") // sets such fields itself
		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() && !canCopy(f.Type, seen) || !f.IsExported() && !own && leadsOn(f.Type) {
				return false
			}
		}
	}
	return true
}

// leadsOn reports whether a value leads to something that may change. A number or a time in a
// package that hides it, such as a decimal, never does.
func leadsOn(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer:
		return t.Elem().PkgPath() != "math/big" && t.Elem().PkgPath() != "time"
	case reflect.Slice, reflect.Map, reflect.Interface, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return leadsOn(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if leadsOn(t.Field(i).Type) {
				return t.PkgPath() != "time"
			}
		}
	}
	return false
}

// Shares reports whether a plain copy of a t leads to what the original leads to, and Copy does not.
func Shares(t reflect.Type) bool { return CanCopy(t) && separatorOf(t) != nil }

// Copy sets a struct to what another one holds, with its own slices, maps and pointers: several
// visitors may get the same record, and code of the project may change it.
func Copy(to, from reflect.Value) {
	to.Set(from)
	if separate := separatorOf(to.Type()); separate != nil {
		separate(to)
	}
}

// separator gives a value, which can be set, its own copy of what it leads to.
type separator func(v reflect.Value)

var (
	separators sync.Map // reflect.Type -> separator, nil for a type that leads to nothing
	building   sync.Mutex
)

func separatorOf(t reflect.Type) separator {
	if known, ok := separators.Load(t); ok {
		return known.(separator)
	}
	building.Lock()
	defer building.Unlock()
	return build(t, map[reflect.Type]bool{})
}

// build makes the separator of a type. outer has the types that are being built around it.
func build(t reflect.Type, outer map[reflect.Type]bool) separator {
	if known, ok := separators.Load(t); ok {
		return known.(separator)
	}
	if outer[t] { // it is complete when a value is copied
		return func(v reflect.Value) {
			if separate := separatorOf(t); separate != nil {
				separate(v)
			}
		}
	}
	outer[t] = true
	made := buildNew(t, func(inner reflect.Type) separator { return build(inner, outer) })
	delete(outer, t)
	separators.Store(t, made)
	return made
}

// separates is a type that does it itself, such as a list of blocks.
type separates interface{ Separate() }

func buildNew(t reflect.Type, build func(reflect.Type) separator) separator {
	if reflect.PointerTo(t).Implements(reflect.TypeFor[separates]()) {
		return func(v reflect.Value) { v.Addr().Interface().(separates).Separate() }
	}
	switch t.Kind() {
	case reflect.Interface:
		return func(v reflect.Value) {
			if !v.IsNil() {
				own := reflect.New(v.Elem().Type()).Elem()
				Copy(own, v.Elem())
				v.Set(own)
			}
		}
	case reflect.Pointer:
		return func(v reflect.Value) {
			if !v.IsNil() {
				own := reflect.New(t.Elem())
				Copy(own.Elem(), v.Elem())
				v.Set(own.Convert(t))
			}
		}
	case reflect.Slice:
		inside := build(t.Elem())
		return func(v reflect.Value) {
			if v.IsNil() {
				return
			}
			own := reflect.MakeSlice(t, v.Len(), v.Len())
			reflect.Copy(own, v)
			for i := range own.Len() {
				if inside == nil {
					break
				}
				inside(own.Index(i))
			}
			v.Set(own)
		}
	case reflect.Map:
		return func(v reflect.Value) {
			if v.IsNil() {
				return
			}
			own := reflect.MakeMapWithSize(t, v.Len())
			for key, value := range v.Seq2() {
				copied := reflect.New(t.Elem()).Elem()
				Copy(copied, value)
				own.SetMapIndex(key, copied)
			}
			v.Set(own)
		}
	case reflect.Array:
		if inside := build(t.Elem()); inside != nil {
			return func(v reflect.Value) {
				for i := range v.Len() {
					inside(v.Index(i))
				}
			}
		}
	case reflect.Struct:
		fields := map[int]separator{}
		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() {
				if inside := build(f.Type); inside != nil {
					fields[i] = inside
				}
			}
		}
		if len(fields) > 0 {
			return func(v reflect.Value) {
				for i, inside := range fields {
					inside(v.Field(i))
				}
			}
		}
	}
	return nil
}
