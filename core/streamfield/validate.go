package streamfield

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// Validate checks that every item is an allowed type and valid, and that each type
// respects its MinCount and MaxCount.
func (s Schema[T]) Validate() error {
	if err := ValidateItems(s.allowedBlocks(), s.Items); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, item := range s.Items {
		counts[item.Type]++
	}
	return s.checkCounts(counts)
}

// ValidateItems checks that every item is allowed and valid. Its errors are for editors.
func ValidateItems(allowed []Block, items []TypedBlock) error {
	for i, item := range items {
		declared, ok := blockOf(allowed, item.Type)
		if !ok {
			return fmt.Errorf("block %d: the type “%s” cannot be used here", i+1, item.Type)
		}
		if err := ValidatePayload(declared, item.Value); err != nil {
			return fmt.Errorf("block %d (%s): %w", i+1, declared.Meta().Label, err)
		}
	}
	return nil
}

// KeepValid leaves out the blocks that Validate refuses, such as one that has only just been
// added. It is for showing a stream that somebody is still writing.
func (s *Schema[T]) KeepValid() { s.Items = ValidItems(s.allowedBlocks(), s.Items) }

// Unfinished is a block with others inside that can go on without the ones that are not valid.
type Unfinished interface {
	KeepValid()
}

// ValidItems is KeepValid for the items of any block that holds others.
func ValidItems(allowed []Block, items []TypedBlock) []TypedBlock {
	valid := make([]TypedBlock, 0, len(items))
	for _, item := range items {
		if declared, ok := blockOf(allowed, item.Type); ok {
			if payload, ok := ValidPart(declared, item.Value); ok {
				valid = append(valid, TypedBlock{Type: item.Type, Value: payload})
			}
		}
	}
	return valid
}

// ValidPart returns what is valid of a payload. ok is false when nothing of it can be shown.
func ValidPart(declared Block, payload json.RawMessage) (part json.RawMessage, ok bool) {
	b, err := Decode(declared, payload)
	if err != nil {
		return nil, false
	}
	if b.Validate() == nil {
		return payload, true
	}
	unfinished, ok := b.(Unfinished)
	if !ok {
		return nil, false
	}
	unfinished.KeepValid()
	if b.Validate() != nil {
		return nil, false
	}
	part, err = json.Marshal(b)
	return part, err == nil
}

// ValidatePayload checks a stored payload against the block that is declared for it.
func ValidatePayload(declared Block, payload json.RawMessage) error {
	b, err := Decode(declared, payload)
	var wrong *json.UnmarshalTypeError
	switch {
	case err == nil:
		return b.Validate()
	case !errors.As(err, &wrong):
		return err
	case wrong.Type.Kind() >= reflect.Int && wrong.Type.Kind() <= reflect.Uint64:
		return errors.New("the value is not a whole number")
	}
	return errors.New("the value is of the wrong kind")
}

// checkCounts enforces MinCount/MaxCount per allowed block type.
func (s Schema[T]) checkCounts(counts map[string]int) error {
	for _, b := range s.allowedBlocks() {
		meta := b.Meta()
		n := counts[b.Type()]
		if meta.MinCount > 0 && n < meta.MinCount {
			return fmt.Errorf("the number of “%s” blocks is %d, and the minimum is %d", meta.Label, n, meta.MinCount)
		}
		if meta.MaxCount > 0 && n > meta.MaxCount {
			return fmt.Errorf("the number of “%s” blocks is %d, and the maximum is %d", meta.Label, n, meta.MaxCount)
		}
	}
	return nil
}
