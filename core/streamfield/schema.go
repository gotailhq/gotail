package streamfield

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// BlockList is a marker type that declares which block types a StreamField
// schema allows. Every schema gets its own small marker type whose Blocks()
// method lists the allowed block prototypes:
//
//	type blogBodySchema struct{}
//
//	func (blogBodySchema) Blocks() []streamfield.Block {
//	    return []streamfield.Block{blocks.CharBlock{}, blocks.RichTextBlock{}}
//	}
//
// The type parameter IS the schema: allowed types are fixed in code and
// checked at validation time. (Go does not support variadic type parameters,
// so the allowed list is declared on the marker type rather than as a
// `Rest ...Block` parameter list.)
type BlockList interface {
	Blocks() []Block
}

// Schema is a StreamField value parameterized by its BlockList marker type.
// It stores an ordered list of typed items and knows its
// allowed block types from the type parameter.
type Schema[T BlockList] struct {
	Items []TypedBlock `json:"items"`

	// Caches derived from T; not serialized.
	allowedList  []Block     `json:"-"`
	allowedMetas []BlockMeta `json:"-"`
}

// TypedBlock is one stored StreamField item: a type identifier plus the raw
// JSON payload of the concrete block (deserialized on access).
type TypedBlock struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`

	// resolved caches the concrete value after deserialization. Not serialized.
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

// decodeBlock unmarshals a stored payload — in either shape — into b, which is
// returned unchanged when there is no payload.
func decodeBlock(b Block, raw json.RawMessage) (Block, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return b, nil
	}
	if err := json.Unmarshal(ObjectPayload(b, raw), b); err != nil {
		return nil, err
	}
	return b, nil
}

// resolveItem returns the concrete block for a stored item, configured like the
// schema's declared prototype of that type — so a declared
// blocks.CharBlock{MaxLength: 5} governs the field — falling back to the
// registry for a type the marker type declares but nothing registered.
func (s Schema[T]) resolveItem(item TypedBlock) (Block, error) {
	if proto, ok := s.blockFor(item.Type); ok {
		return decodeBlock(cloneBlock(proto), item.Value)
	}
	return item.Resolved()
}

// cloneBlock returns a fresh instance of a prototype's concrete type with the
// prototype's configuration copied, so decoding never writes into a prototype
// the schema shares across requests.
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

// allowedBlocks returns the allowed block prototypes declared by T (cached).
func (s *Schema[T]) allowedBlocks() []Block {
	if s.allowedList == nil {
		var m T
		s.allowedList = m.Blocks()
	}
	return s.allowedList
}

// AllowedBlocks returns the schema's allowed block prototypes. It lets admin
// code describe a stream field without knowing the concrete marker type T.
// Value receiver: form description works on non-pointer struct fields.
func (s Schema[T]) AllowedBlocks() []Block { return s.allowedBlocks() }

// blockFor returns the schema's declared prototype for a block type.
func (s Schema[T]) blockFor(blockType string) (Block, bool) {
	for _, b := range s.allowedBlocks() {
		if b.Type() == blockType {
			return b, true
		}
	}
	return nil, false
}

// Allowed reports whether blockType is one of the schema's allowed types.
func (s Schema[T]) Allowed(blockType string) bool {
	_, ok := s.blockFor(blockType)
	return ok
}

// AllowedBlockTypes returns metadata for all allowed blocks (for the admin
// UI), computed from the marker type and cached per instantiation.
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

// ResetCached clears the caches derived from T (used by tests).
func (s *Schema[T]) ResetCached() {
	s.allowedList = nil
	s.allowedMetas = nil
}

// Append adds a concrete block to the stream, rejecting types not allowed by
// the schema. The block is marshaled into its canonical stored TypedBlock form.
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
