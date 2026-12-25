package streamfield

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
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
	if len(raw) == 0 || string(raw) == "null" {
		return b, nil
	}
	if err := json.Unmarshal(ObjectPayload(b, raw), b); err != nil {
		return nil, err
	}
	return b, nil
}

// Decode reads a payload into a copy of declared, which keeps limits such as MaxLength.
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
		return nil, fmt.Errorf("streamfield: decoding block %q: %w", item.Type, err)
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
	return fresh.Interface().(Block)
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
	v, err := json.Marshal(b)
	if err != nil {
		return err
	}
	s.Items = append(s.Items, TypedBlock{Type: b.Type(), Value: FlatPayload(b, v)})
	return nil
}
