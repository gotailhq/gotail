package blocks

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"strings"

	"gotail.org/core/streamfield"
	"gotail.org/internal/logs"
)

// RegisterStreamBlock registers a nested list of the allowed blocks.
func RegisterStreamBlock(typeID string, allowed ...streamfield.Block) streamfield.Block {
	return streamfield.RegisterBlock(&streamInstance{typeID: typeID, allowed: allowed})
}

// streamInstance is an ordered list of blocks from an allowed set.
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

func (s *streamInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(s.typeID), Icon: "list-tree", Description: "Several blocks"}
}

func (s *streamInstance) Validate() error {
	return streamfield.ValidateItems(s.allowed, s.items)
}

func (s *streamInstance) KeepValid() { s.items = streamfield.ValidItems(s.allowed, s.items) }

func (s *streamInstance) KeepKnown() { s.items = streamfield.KnownItems(s.allowed, s.items) }

func (s *streamInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	return streamfield.RenderItems(ctx, s.allowed, s.items)
}

func (s *streamInstance) TemplateData(ctx context.Context) (any, error) {
	out, err := s.RenderPublic(ctx)
	if err != nil {
		logs.For(ctx).Error("gotail: streamfield: blocks left out", "in", s.typeID, "error", err)
	}
	return out, nil
}

func (s *streamInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(s, "stream")
	v.Allowed = make([]streamfield.BlockView, 0, len(s.allowed))
	labels := make([]string, 0, len(s.allowed))
	for _, b := range s.allowed {
		v.Allowed = append(v.Allowed, streamfield.DescribeBlock(b))
		labels = append(labels, v.Allowed[len(v.Allowed)-1].Label)
	}
	v.Description = strings.Join(labels, ", ")
	return v
}

func (s *streamInstance) References(add adder) { streamfield.ItemReferences(s.allowed, s.items, add) }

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
