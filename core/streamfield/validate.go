package streamfield

import (
	"encoding/json"
	"fmt"
)

// Validate checks the whole stream: every item must be an allowed block type,
// each concrete block must pass its own Validate(), and per-type MinCount /
// MaxCount limits from the marker type's block metadata are enforced.
func (s Schema[T]) Validate() error {
	counts := map[string]int{}
	for i, item := range s.Items {
		if !s.Allowed(item.Type) {
			return fmt.Errorf("streamfield: item %d has disallowed block type %q", i, item.Type)
		}
		b, err := s.resolveItem(item)
		if err != nil {
			return err
		}
		counts[item.Type]++
		if err := b.Validate(); err != nil {
			return fmt.Errorf("streamfield: item %d (%s): %w", i, item.Type, err)
		}
	}

	return s.checkCounts(counts)
}

// checkCounts enforces MinCount/MaxCount per allowed block type.
func (s Schema[T]) checkCounts(counts map[string]int) error {
	for _, b := range s.allowedBlocks() {
		meta := b.Meta()
		n := counts[b.Type()]
		if meta.MinCount > 0 && n < meta.MinCount {
			return fmt.Errorf("streamfield: block type %q requires at least %d item(s), got %d", b.Type(), meta.MinCount, n)
		}
		if meta.MaxCount > 0 && n > meta.MaxCount {
			return fmt.Errorf("streamfield: block type %q allows at most %d item(s), got %d", b.Type(), meta.MaxCount, n)
		}
	}
	return nil
}

// ValidateItem validates a single stored item against its concrete block.
func (s Schema[T]) ValidateItem(i int) error {
	if i < 0 || i >= len(s.Items) {
		return fmt.Errorf("streamfield: item index %d out of range", i)
	}
	item := s.Items[i]
	if !s.Allowed(item.Type) {
		return fmt.Errorf("streamfield: item %d has disallowed block type %q", i, item.Type)
	}
	b, err := s.resolveItem(item)
	if err != nil {
		return err
	}
	return b.Validate()
}

// ValidateValue validates a raw JSON payload for one concrete block (used by
// the admin form when editing a single item before saving the whole stream).
// The payload may be in either shape: bare or the block's object form.
func ValidateValue(blockType string, raw json.RawMessage) error {
	b, ok := LookupBlock(blockType)
	if !ok {
		return fmt.Errorf("streamfield: unknown block type %q", blockType)
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(ObjectPayload(b, raw), b); err != nil {
			return fmt.Errorf("streamfield: decoding block %q: %w", blockType, err)
		}
	}
	return b.Validate()
}
