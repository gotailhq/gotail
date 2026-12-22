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
