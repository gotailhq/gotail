package blocks

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"strings"

	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/logs"
)

// StructField is one named field of a struct block.
type StructField struct {
	// Name is the JSON key of this field in the stored value.
	Name string
	// Block sets the type of this field.
	Block streamfield.Block
	// Default pre-fills this field when a new block is added: a literal value, or a
	// func() any that computes one.
	Default any
}

// RegisterStructBlock registers a named group of fields. It panics if two of them have one
// name, or if a field's default does not fit its block.
func RegisterStructBlock(typeID string, fields ...StructField) streamfield.Block {
	checkStructFields(typeID, fields)
	return streamfield.RegisterBlock(&structInstance{typeID: typeID, fields: fields})
}

func checkStructFields(typeID string, fields []StructField) {
	names := map[string]bool{}
	for _, f := range fields {
		if names[f.Name] {
			panic(fmt.Sprintf("streamfield: block %q has two fields %q", typeID, f.Name))
		}
		names[f.Name] = true
		val, ok := resolveDefault(f.Default)
		if !ok {
			continue
		}
		if isChooserType(f.Block) {
			panic(fmt.Sprintf("streamfield: block %q field %q is a chooser; defaults must not point at records", typeID, f.Name))
		}
		raw, err := json.Marshal(val)
		if err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default does not marshal to JSON: %v", typeID, f.Name, err))
		}
		fresh, err := streamfield.Decode(f.Block, raw)
		if err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default %s does not fit %q: %v", typeID, f.Name, string(raw), f.Block.Type(), err))
		}
		if err := fresh.Validate(); err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default %s fails validation: %v", typeID, f.Name, string(raw), err))
		}
	}
}

// resolveDefault returns the concrete default for d, calling it if it is a func() any.
func resolveDefault(d any) (any, bool) {
	if d == nil {
		return nil, false
	}
	if f, ok := d.(func() any); ok {
		if f == nil {
			return nil, false
		}
		return f(), true
	}
	return d, true
}

// isChooserType reports whether a block references another record. Such a block takes
// no default, which would select real data the author never chose.
func isChooserType(b streamfield.Block) bool {
	return strings.HasSuffix(streamfield.DescribeBlock(b).Kind, "_chooser")
}

type structInstance struct {
	typeID string
	fields []StructField
	vals   map[string]json.RawMessage
}

func (s *structInstance) UnmarshalJSON(data []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	s.vals = m
	return nil
}

func (s *structInstance) fieldBlock(name string) streamfield.Block {
	for _, f := range s.fields {
		if f.Name == name {
			return f.Block
		}
	}
	return nil
}

// CanonicaliseNested canonicalises the declared fields and leaves other keys alone.
func (s *structInstance) CanonicaliseNested(raw json.RawMessage, canonicalise streamfield.CanonicaliseFunc) json.RawMessage {
	var vals map[string]json.RawMessage
	if err := json.Unmarshal(raw, &vals); err != nil {
		return raw
	}
	changed := false
	for name, value := range vals {
		next := canonicalise(s.fieldBlock(name), value)
		if !bytes.Equal(next, value) {
			vals[name] = next
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(vals)
	if err != nil {
		return raw
	}
	return out
}

func (s structInstance) MarshalJSON() ([]byte, error) {
	vals := s.vals
	if vals == nil {
		vals = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(vals)
	if err != nil {
		return nil, err
	}
	return s.CanonicaliseNested(raw, streamfield.FlatPayload), nil
}

func (s *structInstance) Type() string { return s.typeID }

func (s *structInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(s.typeID), Icon: "panel", Description: "Several fields"}
}

// Validate checks each present field. Absent fields are optional, and unknown keys
// are ignored for forward compatibility.
func (s *structInstance) Validate() error {
	var unfinished error
	for _, f := range s.fields {
		raw, ok := s.vals[f.Name]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if err := streamfield.ValidatePayload(f.Block, raw); err != nil && !isBlank(f.Block, raw) {
			err = fmt.Errorf("%s: %w", humanize(f.Name), err)
			if streamfield.Unusable(err) {
				return err
			}
			unfinished = cmp.Or(unfinished, err)
		}
	}
	return unfinished
}

// isBlank reports whether nobody has filled in a block that is pointless without a content. As a
// field it may stay empty like all the others.
func isBlank(declared streamfield.Block, raw json.RawMessage) bool {
	b, _ := streamfield.Decode(declared, raw)
	switch b := b.(type) {
	case *EmbedBlock:
		return b.URL == ""
	case *RegexBlock:
		return b.Value == ""
	case *BlockQuoteBlock:
		return *b == BlockQuoteBlock{}
	}
	return false
}

func (s *structInstance) KeepValid() {
	for _, f := range s.fields {
		if raw, sent := s.vals[f.Name]; sent {
			if part, ok := streamfield.ValidPart(f.Block, raw); ok {
				s.vals[f.Name] = part
			} else {
				delete(s.vals, f.Name)
			}
		}
	}
}

func (s *structInstance) KeepKnown() {
	for _, f := range s.fields {
		if raw, sent := s.vals[f.Name]; sent {
			s.vals[f.Name] = streamfield.KnownPart(f.Block, raw)
		}
	}
}

// RenderPublic puts each field but yes and no into an element with its name as the class.
func (s *structInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	var out strings.Builder
	var failed []error
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if _, flag := b.(*BooleanBlock); err == nil && !flag && !isBlank(f.Block, s.vals[f.Name]) {
			var shown template.HTML
			if shown, err = streamfield.Render(ctx, b); shown != "" {
				fmt.Fprintf(&out, `<div class="%s">%s</div>`, html.EscapeString(f.Name), shown)
			}
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	if out.Len() == 0 {
		return "", errors.Join(failed...)
	}
	name := s.typeID[strings.LastIndexByte(s.typeID, '.')+1:]
	return template.HTML(fmt.Sprintf(`<div class="%s">%s</div>`, html.EscapeString(name), out.String())), errors.Join(failed...)
}

// TemplateData has every field. One that fails is as if it had not been filled in.
func (s *structInstance) TemplateData(ctx context.Context) (any, error) {
	data := make(map[string]any, len(s.fields))
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if err != nil {
			b = f.Block
		}
		value, failed := streamfield.Data(ctx, b)
		if err = errors.Join(err, failed); err != nil {
			logs.For(ctx).Error("gotail: streamfield: a field left out", "in", s.typeID, "field", f.Name, "error", err)
		}
		if ref, ok := b.(*snippetRefInstance); ok && value == nil {
			value = snippet.Empty(ref.Table) // so that {{.author.Name}} prints nothing
		}
		data[f.Name] = value
	}
	return data, nil
}

// Describe says what is in the block, because its name is all that the project has told about it.
func (s *structInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(s, "struct")
	fields := make([]streamfield.BlockField, 0, len(s.fields))
	names, kinds := make([]string, 0, len(s.fields)), map[string]int{}
	for _, f := range s.fields {
		bf := streamfield.BlockField{
			Name:  f.Name,
			Label: humanize(f.Name),
			Block: streamfield.DescribeBlock(f.Block),
		}
		// A func() any default is called again for every form.
		if d, ok := resolveDefault(f.Default); ok {
			bf.Default = d
		}
		fields = append(fields, bf)
		names = append(names, f.Name)
		kinds[bf.Block.Kind]++
	}
	v.Fields = fields
	v.Description = humanize(strings.Join(names, ", "))
	switch {
	case kinds["image_chooser"] > 0:
		v.Icon = "image"
	case kinds["stream"] > 1:
		v.Icon = "columns"
	case kinds["url"]+kinds["page_chooser"] > 0:
		v.Icon = "button"
	}
	return v
}

func (s *structInstance) References(add adder) {
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if r, ok := b.(streamfield.ReferringBlock); ok && err == nil {
			r.References(add)
		}
	}
}
