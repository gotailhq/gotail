package streamfield

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"gotail.org/internal/together"
)

// BlockList is a marker type that declares which block types a schema allows:
//
//	type blogBodySchema struct{}
//
//	func (blogBodySchema) Blocks() []streamfield.Block {
//	    return []streamfield.Block{blocks.CharBlock{}, blocks.RichTextBlock{}}
//	}
type BlockList interface {
	Blocks() []Block
}

// Schema is a StreamField value: an ordered list of blocks of the types T allows.
type Schema[T BlockList] struct {
	stored []TypedBlock
	asked  *asked // nil when nothing was ever read or added. The copies of a page have the same, and so the same pointers to its blocks.
	ctx    context.Context
}

// asked is what the project has got from Blocks, and may have changed since.
type asked struct {
	mu   sync.Mutex
	list []Block       // nil until somebody asks
	from map[Block]int // the stored item that a block was made of
}

func (a *asked) blocks() (list []Block, from map[Block]int) {
	if a == nil {
		return nil, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.list, a.from
}

// Unknown is a block that the program cannot read: its type is no longer there, or its content is of another kind. It stays as it is.
type Unknown struct{ Stored TypedBlock }

func (u *Unknown) Type() string { return u.Stored.Type }

// Blocks are pointers to your structs, such as *models.FactBox, and to those of GoTail, such as *blocks.RichTextBlock. What you change in
// them is saved with the page. What the program cannot read is a *Unknown.
func (s Schema[T]) Blocks() []Block {
	if s.asked == nil {
		return nil
	}
	s.asked.mu.Lock()
	defer s.asked.mu.Unlock()
	if s.asked.list == nil {
		allowed := s.AllowedBlocks()
		list, from := make([]Block, len(s.stored)), make(map[Block]int, len(s.stored))
		for i, item := range s.stored {
			b, err := DecodeItem(allowed, item)
			if b == nil || err != nil && isNoStruct(b, item.Value) {
				b = &Unknown{item}
			}
			if s.ctx != nil {
				bindBlock(s.ctx, b)
			}
			list[i], from[b] = b, i
		}
		s.asked.list, s.asked.from = list, from
	}
	return slices.Clip(s.asked.list)
}

// isNoStruct reports whether nothing at all can be read of a struct with fields.
func isNoStruct(b Block, payload json.RawMessage) bool {
	own := formOf(b)
	if own == nil {
		return false
	}
	_, _, err := own.split(payload)
	return err != nil
}

// SetBlocks is for another list: with some more, without some, or in another order.
func (s *Schema[T]) SetBlocks(list []Block) {
	_, from := s.asked.blocks()
	own := make([]Block, len(list))
	for i, b := range list {
		own[i] = pointerTo(b)
	}
	s.asked = &asked{list: own, from: from}
}

// pointerTo makes a pointer of a block, as all others are.
func pointerTo(b Block) Block {
	if b == nil || reflect.ValueOf(b).Kind() == reflect.Pointer {
		return b
	}
	return cloneBlock(b)
}

// items is how the blocks are to be stored. Those that nobody has asked for stay as they are, and of one that has changed only what is
// different, so that nothing gets lost that the program does not know.
func (s Schema[T]) items() ([]TypedBlock, error) {
	list, from := s.asked.blocks()
	if list == nil {
		return s.stored, nil
	}
	allowed := s.AllowedBlocks()
	items := make([]TypedBlock, 0, len(list))
	for n, b := range list {
		if b == nil || reflect.ValueOf(b).Kind() == reflect.Pointer && reflect.ValueOf(b).IsNil() {
			return nil, fmt.Errorf("streamfield: block %d is nil", n+1)
		}
		value, err := Encode(b)
		if err != nil {
			return nil, fmt.Errorf("streamfield: block %d (%s): %w", n+1, b.Type(), err)
		}
		item := TypedBlock{Type: b.Type(), Value: value}
		_, isUnknown := b.(*Unknown)
		if i, isStored := from[b]; isStored && !isUnknown && s.stored[i].Type == item.Type {
			if before, err := DecodeItem(allowed, s.stored[i]); before != nil && (err == nil || !isNoStruct(before, s.stored[i].Value)) {
				if was, err := Encode(before); err == nil {
					item.Value = changedOnly(s.stored[i].Value, was, value)
				}
			}
		} else if !isUnknown && !s.Allowed(item.Type) && !slices.ContainsFunc(s.stored, func(was TypedBlock) bool { return was.Type == item.Type }) {
			return nil, fmt.Errorf("streamfield: disallowed block type %q", item.Type)
		}
		items = append(items, item)
	}
	return items, nil
}

// changedOnly is a stored payload with what is different between was and now, which the program has made of it.
func changedOnly(stored, was, now json.RawMessage) json.RawMessage {
	if bytes.Equal(was, now) {
		return stored
	}
	fields := func(payload json.RawMessage) (of map[string]json.RawMessage) {
		if json.Unmarshal(payload, &of) != nil {
			return nil
		}
		return of
	}
	all, before, after := fields(stored), fields(was), fields(now)
	if all == nil || before == nil || after == nil { // it is a text or a number
		return now
	}
	for name, value := range after {
		if old, isThere := before[name]; !isThere || !bytes.Equal(old, value) {
			all[name] = value
		}
	}
	for name := range before {
		if _, isThere := after[name]; !isThere {
			delete(all, name)
		}
	}
	merged, err := json.Marshal(all)
	if err != nil {
		return now
	}
	return merged
}

// change puts other items in place of all of them.
func (s *Schema[T]) change(to func(allowed []Block, items []TypedBlock) []TypedBlock) {
	if items, err := s.items(); err == nil {
		s.take(to(s.AllowedBlocks(), items))
	}
}

func (s *Schema[T]) take(items []TypedBlock) { s.stored, s.asked = items, &asked{} }

// Separate is for a copy of a page: it gets what the blocks are now, and whoever goes on with the other one does not change it.
func (s *Schema[T]) Separate() {
	if items, err := s.items(); err == nil && s.asked != nil {
		s.take(items)
	}
}

// TypedBlock is one stored item: a block type and its raw JSON payload.
type TypedBlock struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// decodeBlock unmarshals a stored payload, in either shape, into b.
func decodeBlock(b Block, raw json.RawMessage) (Block, error) {
	if own := formOf(b); own != nil {
		return b, own.read(b, raw)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return b, nil
	}
	if err := json.Unmarshal(ObjectPayload(b, raw), b); err != nil {
		return nil, err
	}
	return b, nil
}

// Decode reads a payload into a copy of declared, which keeps limits such as MaxLength. It returns a pointer. With an error it is nil, or
// a struct without the fields that could not be read.
func Decode(declared Block, payload json.RawMessage) (Block, error) {
	return decodeBlock(cloneBlock(declared), payload)
}

// DecodeItem is Decode with the declared block of the item's type, or else the registered one.
func DecodeItem(declared []Block, item TypedBlock) (Block, error) {
	if proto, ok := blockOf(declared, item.Type); ok {
		return Decode(proto, item.Value)
	}
	b, ok := LookupBlock(item.Type)
	if !ok {
		return nil, fmt.Errorf("streamfield: unknown block type %q", item.Type)
	}
	b, err := decodeBlock(b, item.Value)
	if err != nil {
		return b, fmt.Errorf("streamfield: decoding block %q: %w", item.Type, err)
	}
	return b, nil
}

func blockOf(list []Block, blockType string) (Block, bool) {
	for _, b := range list {
		if b.Type() == blockType {
			return b, true
		}
	}
	return nil, false
}

// cloneBlock copies a prototype, so that decoding never writes into a shared one.
func cloneBlock(proto Block) Block {
	v := reflect.Indirect(reflect.ValueOf(proto))
	fresh := reflect.New(v.Type())
	fresh.Elem().Set(v)
	for _, path := range sharedIn(v.Type()) {
		f := fresh.Elem()
		for _, i := range path {
			f = f.Field(i)
		}
		if !f.IsZero() && (f.Kind() != reflect.Interface || together.CanCopy(f.Elem().Type())) {
			together.Copy(f, f)
		}
	}
	return fresh.Interface().(Block)
}

var shared sync.Map // reflect.Type -> [][]int, the path to each field

// sharedIn returns the paths to what JSON would write into and a plain copy of a block shares with
// the original, such as a map. What cannot be copied, such as a database, stays shared.
func sharedIn(t reflect.Type) [][]int {
	if known, ok := shared.Load(t); ok {
		return known.([][]int)
	}
	fields := sharedFields(t, nil)
	shared.Store(t, fields)
	return fields
}

func sharedFields(t reflect.Type, at []int) (fields [][]int) {
	if t.Kind() != reflect.Struct {
		if together.Shares(t) {
			fields = append(fields, at)
		}
		return fields
	}
	for i := range t.NumField() {
		f, path := t.Field(i), append(slices.Clip(at), i)
		switch {
		case f.Tag.Get("json") == "-":
		case f.Type.Kind() == reflect.Struct && (f.Anonymous || f.IsExported()):
			fields = append(fields, sharedFields(f.Type, path)...)
		case f.IsExported() && together.Shares(f.Type):
			fields = append(fields, path)
		}
	}
	return fields
}

// AllowedBlocks returns the prototypes of the blocks that the schema allows.
func (Schema[T]) AllowedBlocks() []Block {
	var list T
	return list.Blocks()
}

func (Schema[T]) isSchema() {}

// Rewrite puts what fn returns in place of the payload of every block.
func (s *Schema[T]) Rewrite(fn CanonicaliseFunc) {
	s.change(func(allowed []Block, items []TypedBlock) []TypedBlock { return rewritten(allowed, items, fn) })
}

func rewritten(allowed []Block, items []TypedBlock, fn CanonicaliseFunc) []TypedBlock {
	items = slices.Clone(items)
	for i, item := range items {
		if b, ok := blockOf(allowed, item.Type); ok {
			items[i].Value = fn(b, item.Value)
		}
	}
	return items
}

// Allowed reports whether blockType is one of the schema's allowed types.
func (s Schema[T]) Allowed(blockType string) bool {
	_, ok := blockOf(s.AllowedBlocks(), blockType)
	return ok
}

// Append adds a block to the stream, rejecting types the schema does not allow. It takes b as it is now.
func (s *Schema[T]) Append(b Block) error {
	if !s.Allowed(b.Type()) {
		return fmt.Errorf("streamfield: disallowed block type %q", b.Type())
	}
	v, err := Encode(b)
	if err != nil {
		return err
	}
	item := TypedBlock{Type: b.Type(), Value: v}
	list, from := s.asked.blocks()
	if list == nil {
		s.take(append(slices.Clip(s.stored), item))
		return nil
	}
	own, err := DecodeItem(s.AllowedBlocks(), item)
	if err != nil {
		return err
	}
	s.asked = &asked{list: append(slices.Clip(list), own), from: from}
	return nil
}
