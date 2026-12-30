package streamfield

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// Validate is ValidateItems for the blocks of the schema.
func (s Schema[T]) Validate() error { return ValidateItems(s.AllowedBlocks(), s.Items) }

// ValidateDraft is for the draft of a page, which may be unfinished. It refuses only what is Unusable.
func (s Schema[T]) ValidateDraft() error {
	if err := ValidateItems(s.AllowedBlocks(), s.Items); Unusable(err) {
		return err
	}
	return nil
}

// ValidateItems checks that every item is allowed and valid, and that there are as many of
// each type as its MinCount and MaxCount say. Its errors are for editors, and it returns the
// first one, or the first that is Unusable.
func ValidateItems(allowed []Block, items []TypedBlock) error {
	counts := map[string]int{}
	var unfinished error
	for i, item := range items {
		declared, ok := blockOf(allowed, item.Type)
		if !ok {
			return unusable{fmt.Errorf("block %d: the type “%s” cannot be used here", i+1, item.Type)}
		}
		if err := ValidatePayload(declared, item.Value); err != nil {
			err = fmt.Errorf("block %d (%s): %w", i+1, MetaOf(declared).Label, err)
			if Unusable(err) {
				return err
			}
			unfinished = cmp.Or(unfinished, err)
		}
		counts[item.Type]++
	}
	if unfinished != nil {
		return unfinished
	}
	for _, b := range allowed {
		meta, n := MetaOf(b), counts[b.Type()]
		if n < meta.MinCount {
			return wrongCount{fmt.Errorf("the number of “%s” blocks is %d, and the minimum is %d", meta.Label, n, meta.MinCount)}
		}
		if meta.MaxCount > 0 && n > meta.MaxCount {
			return wrongCount{fmt.Errorf("the number of “%s” blocks is %d, and the maximum is %d", meta.Label, n, meta.MaxCount)}
		}
	}
	return nil
}

// wrongCount is no reason to leave out blocks that are still being written.
type wrongCount struct{ error }

type unusable struct{ error }

// Unusable reports whether an error of Validate is about a block that the program cannot read or
// does not know. All other errors are about something that is not finished, as it may be in a draft.
func Unusable(err error) bool { return errors.As(err, new(unusable)) }

// KeepValid leaves out the blocks that Validate refuses, such as one that has only just been
// added. It is for showing a stream that somebody is still writing.
func (s *Schema[T]) KeepValid() { s.Items = ValidItems(s.AllowedBlocks(), s.Items) }

// Unfinished is a block with others inside that can go on without the ones that are not valid.
type Unfinished interface {
	KeepValid()
}

// ValidItems is KeepValid for the items of any block that holds others.
func ValidItems(allowed []Block, items []TypedBlock) []TypedBlock {
	return keep(allowed, items, ValidPart)
}

// keep leaves out the blocks that are not allowed, and takes of each other one what part returns.
func keep(allowed []Block, items []TypedBlock, part func(Block, json.RawMessage) (json.RawMessage, bool)) []TypedBlock {
	kept := make([]TypedBlock, 0, len(items))
	for _, item := range items {
		if declared, ok := blockOf(allowed, item.Type); ok {
			if payload, ok := part(declared, item.Value); ok {
				kept = append(kept, TypedBlock{Type: item.Type, Value: payload})
			}
		}
	}
	return kept
}

// KeepKnown leaves out the blocks that are not allowed any more, such as those of a type that is gone from the program.
func (s *Schema[T]) KeepKnown() { s.Items = KnownItems(s.AllowedBlocks(), s.Items) }

// KnownItems is KeepKnown for the items of any block that holds others.
func KnownItems(allowed []Block, items []TypedBlock) []TypedBlock {
	return keep(allowed, items, func(b Block, payload json.RawMessage) (json.RawMessage, bool) { return KnownPart(b, payload), true })
}

// KnownPart returns a payload without the blocks inside of it that are not allowed there any more. A block with others
// inside has a method KeepKnown for that.
func KnownPart(declared Block, payload json.RawMessage) json.RawMessage {
	if own := formOf(declared); own != nil {
		if known, ok := own.keep(declared, payload, func(b Block, value json.RawMessage) (json.RawMessage, bool) { return KnownPart(b, value), true }); ok {
			return known
		}
		return payload
	}
	b := cloneBlock(declared)
	holder, ok := b.(interface{ KeepKnown() })
	if !ok {
		return payload
	}
	if _, err := decodeBlock(b, payload); err != nil {
		return payload
	}
	holder.KeepKnown()
	if known, err := json.Marshal(b); err == nil {
		return known
	}
	return payload
}

// ValidPart returns what is valid of a payload. ok is false when nothing of it can be shown. A field that is still empty is no
// reason for that.
func ValidPart(declared Block, payload json.RawMessage) (part json.RawMessage, ok bool) {
	if own := formOf(declared); own != nil {
		if part, ok = own.keep(declared, payload, ValidPart); !ok {
			return nil, false
		}
		b, err := Decode(declared, part)
		return part, err == nil && Validate(b) == nil
	}
	b, err := Decode(declared, payload)
	if err != nil {
		return nil, false
	}
	if Validate(b) == nil {
		return payload, true
	}
	unfinished, ok := b.(Unfinished)
	if !ok {
		return nil, false
	}
	unfinished.KeepValid()
	if err := Validate(b); err != nil && !errors.As(err, new(wrongCount)) {
		return nil, false
	}
	part, err = json.Marshal(b)
	return part, err == nil
}

// Validate asks the block itself, if it has a rule. For all that is wrong with a stored one see ValidatePayload.
func Validate(b Block) error {
	if own, ok := b.(WithValidate); ok {
		return own.Validate()
	}
	return nil
}

// ValidatePayload checks a stored payload against the block that is declared for it.
func ValidatePayload(declared Block, payload json.RawMessage) error {
	if own := formOf(declared); own != nil {
		return own.check(declared, payload)
	}
	b, err := Decode(declared, payload)
	if err != nil {
		return unusable{inWords(err)}
	}
	if err := refuseHalf(declared, payload); err != nil {
		return err
	}
	return Validate(b)
}

// inWords is an error of the JSON decoder for editors.
func inWords(err error) error {
	var wrong *json.UnmarshalTypeError
	switch {
	case !errors.As(err, &wrong):
		return err
	case wrong.Type.Kind() >= reflect.Int && wrong.Type.Kind() <= reflect.Uint64:
		return errors.New("the value is not a whole number")
	}
	return errors.New("the value is of the wrong kind")
}

// half is what the admin sends for a date without a year or a time without minutes. A draft must not take it: it is nothing that
// could be finished later, and what was there before would be gone.
var half = []byte(`"unfinished"`)

var halfOf = map[string]string{"date": "the date is not complete", "time": "the time is not complete", "datetime": "the date or the time is not complete"}

func refuseHalf(declared Block, payload json.RawMessage) error {
	if !bytes.Contains(payload, half) {
		return nil
	}
	v := DescribeBlock(declared)
	if words := halfOf[v.Kind]; words != "" {
		return unusable{errors.New(words)}
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(payload, &fields)
	for _, f := range v.Fields {
		if words := halfOf[f.Kind]; words != "" && bytes.Equal(fields[f.Name], half) {
			return unusable{fmt.Errorf("%s: %s", f.Label, words)}
		}
	}
	return nil
}
