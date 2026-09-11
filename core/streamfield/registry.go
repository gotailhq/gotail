package streamfield

import (
	"fmt"
	"reflect"
	"sort"
	"sync"
)

type blockEntry struct {
	proto Block
	new   func() Block
}

var (
	regMu    sync.RWMutex
	blockReg = map[string]blockEntry{}
)

// concreteType derives the concrete Go type of a block value.
func concreteType(b Block) reflect.Type {
	v := reflect.ValueOf(b)
	if v.Kind() == reflect.Pointer {
		return v.Elem().Type()
	}
	return v.Type()
}

// RegisterBlock registers a plain block prototype under its Type()
// identifier. Fresh instances are allocated on demand via reflection, so this
// works for self-describing blocks (field primitives and choosers).
func RegisterBlock(b Block) {
	if b == nil {
		panic("streamfield: cannot register nil block")
	}
	t := b.Type()
	if t == "" {
		panic("streamfield: block has empty Type()")
	}
	typ := concreteType(b)
	RegisterNamed(t, b, func() Block { return reflect.New(typ).Interface().(Block) })
}

// RegisterNamed registers a block under an explicit type ID with a custom
// factory. This is how configurable blocks (StructBlock, StreamBlock,
// ChoiceBlock, MultipleChoiceBlock) are registered: their per-instance
// configuration (fields, allowed types, choices) is captured by the factory
// closure and is not part of the serialized value.
func RegisterNamed(typeID string, proto Block, factory func() Block) {
	if typeID == "" {
		panic("streamfield: cannot register block with empty type ID")
	}
	if proto == nil || factory == nil {
		panic("streamfield: RegisterNamed requires a prototype and a factory")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := blockReg[typeID]; exists {
		panic(fmt.Sprintf("streamfield: block type %q already registered", typeID))
	}
	blockReg[typeID] = blockEntry{proto: proto, new: factory}
}

// LookupBlock returns a fresh instance of the registered block type. The
// caller unmarshals JSON into it.
func LookupBlock(blockType string) (Block, bool) {
	regMu.RLock()
	e, ok := blockReg[blockType]
	regMu.RUnlock()
	if !ok {
		return nil, false
	}
	return e.new(), true
}

// AllBlockTypes returns all registered block type identifiers, sorted.
func AllBlockTypes() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(blockReg))
	for t := range blockReg {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ResetBlocks clears the registry. Intended for tests.
func ResetBlocks() {
	regMu.Lock()
	defer regMu.Unlock()
	blockReg = map[string]blockEntry{}
}
