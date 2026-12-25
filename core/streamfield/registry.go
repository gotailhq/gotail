package streamfield

import (
	"fmt"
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

// ResetBlocks clears the registry. Intended for tests.
func ResetBlocks() {
	regMu.Lock()
	defer regMu.Unlock()
	blockReg = map[string]Block{}
}
