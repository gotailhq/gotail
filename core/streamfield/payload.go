package streamfield

import (
	"bytes"
	"encoding/json"
)

// Payloads have two shapes: bare for a block that stores one value (ScalarBlock)
// and the block's own JSON object for everything else. FlatPayload is the shape
// payloads are stored and emitted in, ObjectPayload the shape a block's own
// UnmarshalJSON expects; both accept either input shape, so a stored payload
// written before the bare shape existed still decodes and turns canonical on
// its next save.

// CanonicaliseFunc returns one block payload in its canonical shape.
type CanonicaliseFunc func(b Block, payload json.RawMessage) json.RawMessage

// NestedCanonicaliser is implemented by composite blocks (struct, stream) that
// know the blocks nested inside their own payload, so a nested payload is
// stored in the same shape as a top-level one.
type NestedCanonicaliser interface {
	// CanonicaliseNested returns raw with every nested payload canonicalised by
	// the given function, unchanged when there is nothing to canonicalise.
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

// FlatPayload returns a block payload in its canonical shape: the bare value for
// a block that stores one, the payload's own JSON object otherwise. A payload
// already in the bare or object shape is returned as it is.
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

// ObjectPayload returns a payload in the object form the block's own
// UnmarshalJSON expects: a bare value is wrapped under the block's ScalarKey.
// Object payloads, and blocks that store an object, come back unchanged.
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
