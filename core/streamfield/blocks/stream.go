package blocks

import (
	"bytes"
	"encoding/json"

	"gotail.org/core/streamfield"
)

// streamInstance is a field for a list of blocks.
type streamInstance struct {
	typeID  string
	allowed []streamfield.Block
	items   []streamfield.TypedBlock
}

func (s *streamInstance) UnmarshalJSON(data []byte) error {
	items, err := itemsFromWire(data)
	if err != nil {
		return err
	}
	s.items, _ = canonicalItems(items, streamfield.FlatPayload)
	return nil
}

func (s *streamInstance) CanonicaliseNested(raw json.RawMessage, canonicalise streamfield.CanonicaliseFunc) json.RawMessage {
	items, err := itemsFromWire(raw)
	if err != nil {
		return raw
	}
	items, changed := canonicalItems(items, canonicalise)
	if !changed {
		return raw
	}
	out, err := json.Marshal(struct {
		Items []streamfield.TypedBlock `json:"items"`
	}{Items: items})
	if err != nil {
		return raw
	}
	return out
}

func (s streamInstance) MarshalJSON() ([]byte, error) {
	if s.items == nil {
		s.items = []streamfield.TypedBlock{}
	}
	return json.Marshal(struct {
		Items []streamfield.TypedBlock `json:"items"`
	}{Items: s.items})
}

func (s *streamInstance) Type() string { return s.typeID }

func (s *streamInstance) AllowedBlocks() []streamfield.Block { return s.allowed }

func (s *streamInstance) Validate() error {
	return streamfield.ValidateItems(s.allowed, s.items)
}

func (s *streamInstance) KeepValid() { s.items = streamfield.ValidItems(s.allowed, s.items) }

func (s *streamInstance) KeepKnown() { s.items = streamfield.KnownItems(s.allowed, s.items) }

func (s *streamInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(s, "stream")
	v.Allowed = make([]streamfield.BlockView, 0, len(s.allowed))
	for _, b := range s.allowed {
		v.Allowed = append(v.Allowed, streamfield.DescribeBlock(b))
	}
	return v
}

// itemsFromWire parses {"items":[...]} or a bare array. Another object was stored by a block that has
// become a list since then. That is an error, or nobody would hear that its content is not shown.
func itemsFromWire(data []byte) ([]streamfield.TypedBlock, error) {
	var wire struct {
		Items []streamfield.TypedBlock `json:"items"`
	}
	if json.Unmarshal(data, &wire) == nil && (wire.Items != nil || isEmptyList(data)) {
		return wire.Items, nil
	}
	err := json.Unmarshal(data, &wire.Items)
	return wire.Items, err
}

func isEmptyList(object []byte) bool {
	var fields map[string]json.RawMessage
	err := json.Unmarshal(object, &fields)
	return err == nil && (len(fields) == 0 || fields["items"] != nil)
}

// canonicalItems canonicalises every nested payload and reports whether any changed.
func canonicalItems(items []streamfield.TypedBlock, canonicalise streamfield.CanonicaliseFunc) ([]streamfield.TypedBlock, bool) {
	changed := false
	for i := range items {
		b, found := streamfield.LookupBlock(items[i].Type)
		if !found {
			continue
		}
		next := canonicalise(b, items[i].Value)
		if !bytes.Equal(next, items[i].Value) {
			items[i].Value = next
			changed = true
		}
	}
	return items, changed
}
