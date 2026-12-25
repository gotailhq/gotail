package formfield_test

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

type anyBlock struct{}

func (anyBlock) Blocks() []streamfield.Block { return nil }

type ownList struct{ streamfield.Schema[anyBlock] }

// walk says which blocks it allows, but it is no Schema and holds more than blocks.
type walk struct {
	Title string
	Items []streamfield.TypedBlock
}

func (walk) AllowedBlocks() []streamfield.Block { return nil }

func TestOfTakesOnlyListsOfBlocks(t *testing.T) {
	var names []string
	for _, f := range formfield.Of(reflect.TypeFor[struct {
		Body  streamfield.Schema[anyBlock]
		Aside *streamfield.Schema[anyBlock]
		Own   ownList
		Tour  struct {
			Title string
			Items []string
		}
		Walk  walk
		Place struct{ Name string }
	}]()) {
		names = append(names, f.Name)
	}
	if want := []string{"Body", "Aside", "Own"}; !slices.Equal(names, want) {
		t.Errorf("a form has %v, want %v", names, want)
	}
}

type label string

func TestConvert(t *testing.T) {
	n := 5
	for _, c := range []struct {
		target, val, want any // a nil want means refused
	}{
		{0, 5, 5},
		{&n, 5, 5},
		{uint(0), 5, uint(5)},
		{int8(0), 127, int8(127)},
		{int8(0), 128, nil},
		{uint8(0), -1, nil},
		{uint64(0), -1, nil},
		{int64(0), uint64(math.MaxUint64), nil},
		{0.0, 5, 5.0},
		{float32(0), 0.1, float32(0.1)},
		{0, 1.5, nil},
		{0, 2.0, 2},
		{label(""), "x", label("x")},
		{"", 5, nil},
		{false, true, true},
		{0, nil, nil},
	} {
		got, ok := formfield.Convert(reflect.TypeOf(c.target), c.val)
		if ok != (c.want != nil) {
			t.Errorf("Convert(%T, %v) ok = %v", c.target, c.val, ok)
		} else if ok && got.Interface() != c.want {
			t.Errorf("Convert(%T, %v) = %v, want %v", c.target, c.val, got, c.want)
		}
	}
}
