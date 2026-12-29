package streamfield

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
)

var (
	regMu    sync.RWMutex
	blockReg = map[string]Block{}
)

// RegisterBlock registers a block under its Type(), with its settings, and returns it.
func RegisterBlock(b Block) Block {
	if b == nil {
		panic("streamfield: cannot register nil block")
	}
	typeID := b.Type()
	if typeID == "" {
		panic("streamfield: block has empty Type()")
	}
	v := reflect.ValueOf(b)
	if v.Kind() != reflect.Pointer {
		v = reflect.New(v.Type()) // which is what a page works with, see cloneBlock
	}
	for name, wanted := range map[string]string{ // by their names, because the package of the first one imports this one
		"GetContext":   "func(*gotail.Request) (interface {}, error)",
		"RenderPublic": "func(context.Context) (template.HTML, error)",
		"TemplatePath": "func() string",
	} {
		if m := v.MethodByName(name); m.IsValid() && m.Type().String() != wanted {
			panic(fmt.Sprintf("streamfield: %T: the method %s has to be %s", b, name, wanted))
		}
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := blockReg[typeID]; exists {
		panic(fmt.Sprintf("streamfield: block type %q already registered", typeID))
	}
	blockReg[typeID] = b
	return b
}

// LookupBlock returns a copy of the registered block.
func LookupBlock(blockType string) (Block, bool) {
	regMu.RLock()
	b, ok := blockReg[blockType]
	regMu.RUnlock()
	if !ok {
		return nil, false
	}
	return cloneBlock(b), true
}

// RegisteredBlocks returns copies of all of them, by their Type().
func RegisteredBlocks() []Block {
	regMu.RLock()
	defer regMu.RUnlock()
	all := make([]Block, 0, len(blockReg))
	for _, typeID := range slices.Sorted(maps.Keys(blockReg)) {
		all = append(all, cloneBlock(blockReg[typeID]))
	}
	return all
}

// ResetBlocks clears the registry. Intended for tests.
func ResetBlocks() {
	regMu.Lock()
	defer regMu.Unlock()
	blockReg = map[string]Block{}
}
