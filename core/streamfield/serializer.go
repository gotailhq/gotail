package streamfield

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// GormDataType declares the column type for Schema fields. The jsonb payload
// is portable: it is plain JSON, so SQLite tests and Postgres production both
// work without dialect-specific SQL.
func (s Schema[T]) GormDataType() string { return "jsonb" }

// Value serializes the stream as {"items":[...]} for storage, with every payload
// in its canonical shape — so a row written before the bare shape existed is
// rewritten canonical the next time it is saved.
func (s Schema[T]) Value() (driver.Value, error) {
	wire := struct {
		Items []TypedBlock `json:"items"`
	}{Items: s.canonicalItems()}
	if wire.Items == nil {
		wire.Items = []TypedBlock{}
	}
	b, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// canonicalItems returns the schema's items with every payload in its canonical
// shape, leaving the schema itself untouched.
func (s Schema[T]) canonicalItems() []TypedBlock {
	if s.Items == nil {
		return nil
	}
	out := make([]TypedBlock, len(s.Items))
	copy(out, s.Items)
	for i := range out {
		if b, ok := s.blockFor(out[i].Type); ok {
			out[i].Value = FlatPayload(b, out[i].Value)
		}
	}
	return out
}

// Scan deserializes a stored payload into the schema's items, in canonical
// shape. Disallowed block types are rejected immediately (allowed types are
// enforced at storage boundaries too).
func (s *Schema[T]) Scan(value any) error {
	if value == nil {
		s.Items = nil
		return nil
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("streamfield: unsupported scan type %T", value)
	}
	if len(raw) == 0 || string(raw) == "null" {
		s.Items = nil
		return nil
	}
	var wire struct {
		Items []TypedBlock `json:"items"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return fmt.Errorf("streamfield: decoding items: %w", err)
	}
	for i, item := range wire.Items {
		b, ok := s.blockFor(item.Type)
		if !ok {
			return fmt.Errorf("streamfield: item %d has disallowed block type %q", i, item.Type)
		}
		wire.Items[i].Value = FlatPayload(b, item.Value)
	}
	s.Items = wire.Items
	return nil
}

// MarshalJSON serializes the schema for embedding in page extras JSON.
func (s Schema[T]) MarshalJSON() ([]byte, error) {
	v, err := s.Value()
	if err != nil {
		return nil, err
	}
	b, ok := v.([]byte)
	if !ok {
		return nil, fmt.Errorf("streamfield: unexpected Value type %T", v)
	}
	return b, nil
}

// UnmarshalJSON deserializes the schema from embedded page extras JSON.
func (s *Schema[T]) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		s.Items = nil
		return nil
	}
	return s.Scan(data)
}
