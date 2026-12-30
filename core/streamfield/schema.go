package streamfield

import (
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
	Items []TypedBlock `json:"items"`

	ctx context.Context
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
	allowed := s.AllowedBlocks()
	for i, item := range s.Items {
		if b, ok := blockOf(allowed, item.Type); ok {
			s.Items[i].Value = fn(b, item.Value)
		}
	}
}

// Allowed reports whether blockType is one of the schema's allowed types.
func (s Schema[T]) Allowed(blockType string) bool {
	_, ok := blockOf(s.AllowedBlocks(), blockType)
	return ok
}

// Append adds a block to the stream, rejecting types the schema does not allow.
func (s *Schema[T]) Append(b Block) error {
	if !s.Allowed(b.Type()) {
		return fmt.Errorf("streamfield: disallowed block type %q", b.Type())
	}
	v, err := Encode(b)
	if err != nil {
		return err
	}
	s.Items = append(s.Items, TypedBlock{Type: b.Type(), Value: v})
	return nil
}
