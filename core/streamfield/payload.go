package streamfield

import (
	"bytes"
	"encoding/json"
)

// A payload is stored bare for a ScalarBlock and as a JSON object otherwise. Both
// shapes are accepted on read, because older rows hold only objects.

// CanonicaliseFunc returns one block payload in its canonical shape.
type CanonicaliseFunc func(b Block, payload json.RawMessage) json.RawMessage

// NestedCanonicaliser is implemented by composite blocks, so that the payloads nested
// inside them are stored in the canonical shape too.
type NestedCanonicaliser interface {
	// CanonicaliseNested returns raw with every nested payload canonicalised.
	CanonicaliseNested(raw json.RawMessage, canonicalise CanonicaliseFunc) json.RawMessage
}

// scalarKey returns the JSON key a block stores its single value under.
func scalarKey(b Block) (string, bool) {
	s, ok := b.(ScalarBlock)
	if !ok {
		return "", false
	}
	return s.ScalarKey(), true
}

// FlatPayload returns a payload in its canonical shape: the bare value for a
// ScalarBlock, the block's JSON object otherwise.
func FlatPayload(b Block, raw json.RawMessage) json.RawMessage {
	if b == nil || len(raw) == 0 {
		return raw
	}
	trimmed := bytes.TrimSpace(raw)
	if key, ok := scalarKey(b); ok && len(trimmed) > 0 && trimmed[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			if value, found := obj[key]; found {
				trimmed = value
			}
		}
	}
	if nester, ok := b.(NestedCanonicaliser); ok {
		trimmed = nester.CanonicaliseNested(trimmed, FlatPayload)
	}
	if bytes.Equal(trimmed, raw) {
		return raw
	}
	return trimmed
}

// ObjectPayload returns a payload in the object form a block's UnmarshalJSON expects.
func ObjectPayload(b Block, raw json.RawMessage) json.RawMessage {
	if b == nil || len(raw) == 0 {
		return raw
	}
	key, ok := scalarKey(b)
	if !ok {
		return raw
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" || trimmed[0] == '{' {
		return raw
	}
	wrapped, err := json.Marshal(map[string]json.RawMessage{key: trimmed})
	if err != nil {
		return raw
	}
	return wrapped
}
