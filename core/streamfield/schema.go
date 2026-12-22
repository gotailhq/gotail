package streamfield

import (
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

	// Caches derived from T; not serialized.
	allowedList  []Block     `json:"-"`
	allowedMetas []BlockMeta `json:"-"`
}

// TypedBlock is one stored item: a block type and its raw JSON payload.
type TypedBlock struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`

	// resolved caches the decoded block.
	resolved Block `json:"-"`
}

// Resolved lazily deserializes and returns the concrete block for this item.
func (tb *TypedBlock) Resolved() (Block, error) {
	if tb.resolved != nil {
		return tb.resolved, nil
	}
	b, ok := LookupBlock(tb.Type)
	if !ok {
		return nil, fmt.Errorf("streamfield: unknown block type %q", tb.Type)
	}
	b, err := decodeBlock(b, tb.Value)
	if err != nil {
		return nil, fmt.Errorf("streamfield: decoding block %q: %w", tb.Type, err)
	}
	tb.resolved = b
	return b, nil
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

// Decode reads a stored payload into a copy of declared, so that a declared
// blocks.CharBlock{MaxLength: 5} keeps its limit.
func Decode(declared Block, payload json.RawMessage) (Block, error) {
	return decodeBlock(cloneBlock(declared), payload)
}

func (s Schema[T]) resolveItem(item TypedBlock) (Block, error) {
	return DecodeItem(s.allowedBlocks(), item)
}

// DecodeItem is Decode with the declared block of the item's type.
func DecodeItem(declared []Block, item TypedBlock) (Block, error) {
	if proto, ok := blockOf(declared, item.Type); ok {
		return Decode(proto, item.Value)
	}
	return item.Resolved()
}

func blockOf(list []Block, blockType string) (Block, bool) {
	for _, b := range list {
		if b.Type() == blockType {
			return b, true
		}
	}
	return nil, false
}

// cloneBlock copies a prototype, so that decoding never writes into one that is
// shared across requests.
func cloneBlock(proto Block) Block {
	t := concreteType(proto)
	if reflect.TypeOf(proto).Kind() == reflect.Pointer {
		fresh := reflect.New(t)
		fresh.Elem().Set(reflect.ValueOf(proto).Elem())
		return fresh.Interface().(Block)
	}
	fresh := reflect.New(t)
	fresh.Elem().Set(reflect.ValueOf(proto))
	return fresh.Interface().(Block)
}

func (s *Schema[T]) allowedBlocks() []Block {
	if s.allowedList == nil {
		var m T
		s.allowedList = m.Blocks()
	}
	return s.allowedList
}

// AllowedBlocks returns the schema's allowed block prototypes. The value receiver
// lets forms call it on fields that are not pointers.
func (s Schema[T]) AllowedBlocks() []Block { return s.allowedBlocks() }

// Allowed reports whether blockType is one of the schema's allowed types.
func (s Schema[T]) Allowed(blockType string) bool {
	_, ok := blockOf(s.allowedBlocks(), blockType)
	return ok
}

// AllowedBlockTypes returns the metadata of all allowed blocks.
func (s *Schema[T]) AllowedBlockTypes() []BlockMeta {
	if s.allowedMetas == nil {
		list := s.allowedBlocks()
		s.allowedMetas = make([]BlockMeta, 0, len(list))
		for _, b := range list {
			s.allowedMetas = append(s.allowedMetas, b.Meta())
		}
	}
	return s.allowedMetas
}

// ResetCached clears the caches derived from T.
func (s *Schema[T]) ResetCached() {
	s.allowedList = nil
	s.allowedMetas = nil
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
