package streamfield

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/gotailhq/gotail/internal/samejson"
)

// GormDataType declares the column type. SQLite accepts jsonb as well as Postgres.
func (s Schema[T]) GormDataType() string { return "jsonb" }

// Value serializes the stream as {"items":[...]}, with every payload in its canonical
// shape. It is text, because without prepared statements pgx sends bytes as a bytea.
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
	b, err = samejson.Canonical(b)
	return string(b), err
}

func (s Schema[T]) canonicalItems() []TypedBlock {
	if s.Items == nil {
		return nil
	}
	out := make([]TypedBlock, len(s.Items))
	copy(out, s.Items)
	for i := range out {
		if b, ok := blockOf(s.allowedBlocks(), out[i].Type); ok {
			out[i].Value = FlatPayload(b, out[i].Value)
		}
	}
	return out
}

// Scan loads a stored stream, with the blocks that are no longer allowed. Validate refuses those.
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
		first, ok := s.fromText(raw)
		if !ok {
			return fmt.Errorf("streamfield: decoding items: %w", err)
		}
		wire.Items = first
	}
	s.Items = wire.Items
	s.Items = s.canonicalItems()
	return nil
}

// fromText makes the first block of a text, for a field that was one before.
func (s *Schema[T]) fromText(raw []byte) ([]TypedBlock, bool) {
	text := string(raw)
	_ = json.Unmarshal(raw, &text) // it is raw in a text column, and a string in JSON
	for _, kind := range []string{"rich_text", "textarea", "text"} {
		for _, b := range s.allowedBlocks() {
			if DescribeBlock(b).Kind != kind {
				continue
			}
			if text == "" {
				return nil, true
			}
			if kind == "rich_text" && !strings.Contains(text, "<") {
				text = "<p>" + html.EscapeString(text) + "</p>"
			}
			value, err := json.Marshal(text)
			return []TypedBlock{{Type: b.Type(), Value: value}}, err == nil
		}
	}
	return nil, false
}

func (s Schema[T]) MarshalJSON() ([]byte, error) {
	v, err := s.Value()
	if err != nil {
		return nil, err
	}
	return []byte(v.(string)), nil
}

func (s *Schema[T]) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		s.Items = nil
		return nil
	}
	return s.Scan(data)
}
