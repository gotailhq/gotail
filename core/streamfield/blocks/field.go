package blocks

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

func init() { streamfield.UseLooks(lookOf) }

// lookOf returns the block that the admin edits a field of a struct with. A field of a page of the same type looks the same.
func lookOf(f reflect.StructField) (b streamfield.Block, refers string) {
	if formfield.IsList(f.Type) && formfield.IsRef(f.Type.Elem()) {
		one := f
		one.Type = f.Type.Elem()
		list := &refList{name: formfield.BlockName(f)}
		list.one, refers = lookOf(one)
		list.min, list.max, _ = formfield.Limits(f)
		if by, ok := formfield.TagBy(f); ok {
			list.tagBy = formfield.Name(by)
		}
		return list, refers
	}
	t, name := formfield.Base(f.Type), formfield.BlockName(f)
	switch ref := reflect.Zero(t).Interface().(type) {
	case interface{ SnippetTable() string }:
		return &snippetRefInstance{TypeID: name, Table: ref.SnippetTable(), from: ref.SnippetTable()}, ref.SnippetTable()
	case interface{ PageTypes() []string }:
		return &pageChooserInstance{typeID: name, types: ref.PageTypes()}, "page"
	case media.ImageRef:
		return &imageChooserInstance{typeID: name, formats: formfield.Formats(f.Tag)}, "image"
	case media.DocumentRef:
		return &documentChooserInstance{typeID: name, extensions: formfield.Formats(f.Tag)}, "document"
	case richtext.RichText:
		return &richTextInstance{typeID: name, offers: formfield.Features(f)}, ""
	case time.Time:
		return map[string]streamfield.Block{"date": DateBlock{}, "time": TimeBlock{}, "datetime": DateTimeBlock{}}[formfield.DateMode(f.Tag)], ""
	case streamfield.DescribableSchema:
		return &streamInstance{typeID: name, allowed: ref.AllowedBlocks()}, ""
	}
	if options := formfield.ChoicesOf(t); len(options) > 0 {
		return &fieldChoice{name: name, options: options}, ""
	}
	min, max, step := formfield.Limits(f)
	if formfield.IsList(f.Type) {
		return &fieldChoice{name: name, options: formfield.ChoicesOf(t.Elem()), isMany: true, min: min, max: max}, ""
	}
	switch kind := t.Kind(); {
	case kind == reflect.String:
		return &fieldText{name: name, max: formfield.MaxLength(f), isLong: formfield.IsLong(f)}, ""
	case kind == reflect.Bool:
		return BooleanBlock{}, ""
	case kind == reflect.Float32 || kind == reflect.Float64:
		return &numberInstance{TypeID: name, kind: NumberFloat, Params: NumberParams{min, max, step}}, ""
	case kind >= reflect.Int && kind <= reflect.Uint64:
		low, high := wholeRange(kind, t.Bits())
		if min == nil {
			min = low
		}
		if max == nil {
			max = high
		}
		return &numberInstance{TypeID: name, kind: NumberInt, Params: NumberParams{min, max, step}}, ""
	}
	return nil, ""
}

// wholeRange is what fits in a whole number, as far as anybody has to be told.
func wholeRange(kind reflect.Kind, bits int) (low, high *float64) {
	isSigned := kind <= reflect.Int64
	if isSigned {
		bits--
	} else {
		low = F64(0)
	}
	if bits < 63 {
		high = F64(math.Ldexp(1, bits) - 1)
		if isSigned {
			low = F64(-math.Ldexp(1, bits))
		}
	}
	return low, high
}

// fieldText is a text in a field of a struct.
type fieldText struct {
	name   string
	max    int // characters, or 0 for no limit
	isLong bool
	Value  string `json:"value"`
}

func (t *fieldText) Type() string    { return t.name }
func (*fieldText) ScalarKey() string { return "value" }

func (t *fieldText) Validate() error {
	if n := utf8.RuneCountInString(t.Value); t.max > 0 && n > t.max {
		return fmt.Errorf("the text has %d characters, and the maximum is %d", n, t.max)
	}
	return nil
}

func (t *fieldText) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(t, "text")
	if t.isLong {
		v.Kind = "textarea"
	}
	v.MaxLength = t.max
	return v
}

// fieldChoice is one value of a type with Choices, or a list of them. The admin sends a number as a text.
type fieldChoice struct {
	name     string
	options  []formfield.Choice
	isMany   bool
	min, max *float64 // how many
	chosen   []string
}

func (c *fieldChoice) Type() string { return c.name }

func (c *fieldChoice) ScalarKey() string {
	if c.isMany {
		return "values"
	}
	return "value"
}

func (c *fieldChoice) UnmarshalJSON(data []byte) error {
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	values := []json.RawMessage{stored[c.ScalarKey()]}
	if c.chosen = nil; values[0] == nil {
		return nil
	}
	if c.isMany {
		if err := json.Unmarshal(values[0], &values); err != nil {
			return err
		}
	}
	for _, value := range values {
		var text string
		if json.Unmarshal(value, &text) != nil {
			var number json.Number
			if err := json.Unmarshal(value, &number); err != nil {
				return err
			}
			text = number.String()
		}
		if text != "" {
			c.chosen = append(c.chosen, text)
		}
	}
	return nil
}

func (c *fieldChoice) Validate() error {
	for _, value := range c.chosen {
		if !slices.ContainsFunc(c.options, func(o formfield.Choice) bool { return o.Value == value }) {
			return fmt.Errorf("“%s” is not one of the choices", value)
		}
	}
	return checkCount(len(c.chosen), c.min, c.max)
}

// checkCount allows none as well: whether something has to be chosen at all is for the whole block to say.
func checkCount(chosen int, min, max *float64) error {
	if n := float64(chosen); max != nil && n > *max {
		return fmt.Errorf("at most %v can be chosen", *max)
	} else if min != nil && n > 0 && n < *min {
		return fmt.Errorf("at least %v have to be chosen", *min)
	}
	return nil
}

// refList is a list of images, documents, pages or snippets. It is stored as their numbers: [7,12].
type refList struct {
	name     string
	one      streamfield.Block // chooses one of them
	min, max *float64
	tagBy    string
	IDs      []uint `json:"ids"`
}

func (l *refList) Type() string    { return l.name }
func (*refList) ScalarKey() string { return "ids" }
func (l *refList) Validate() error { return checkCount(len(l.IDs), l.min, l.max) }

func (l *refList) Describe() streamfield.BlockView {
	v := streamfield.DescribeBlock(l.one)
	v.Of, v.Kind, v.Min, v.Max, v.TagBy = v.Kind, "list", l.min, l.max, l.tagBy
	return v
}

func (c *fieldChoice) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "choice")
	if c.isMany {
		v.Kind, v.Min, v.Max = "multi_choice", c.min, c.max
	}
	for _, o := range c.options {
		v.Options = append(v.Options, streamfield.BlockOption{Value: o.Value, Label: o.Label})
	}
	return v
}
