package blocks

import (
	"context"
	"encoding/json"
	"html/template"
	"strings"
	"testing"

	"gotail.org/core/streamfield"
)

// customBlock is a block without a Describer: it must fall back to raw_json.
type customBlock struct {
	Value string `json:"value"`
}

func (b customBlock) Type() string { return "custom" }
func (b customBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Custom", Category: "Field"}
}
func (b customBlock) Validate() error                                       { return nil }
func (b customBlock) RenderPublic(_ context.Context) (template.HTML, error) { return "", nil }
func TestDescribeBlocks(t *testing.T) {
	streamfield.ResetBlocks()
	RegisterAll()
	structB := RegisterStructBlock("struct.card",
		StructField{Name: "Title", Block: CharBlock{}},
		StructField{Name: "Body", Block: RichTextBlock{}},
	)
	streamB := RegisterStreamBlock("stream.gallery", ImageChooserBlock{}, CharBlock{})
	choiceB := RegisterChoiceBlock("choice.status", ChoiceOption{Value: "draft", Label: "Draft"}, ChoiceOption{Value: "live", Label: "Live"})

	cases := map[string]string{
		"char":             "text",
		"text":             "textarea",
		"email":            "email",
		"integer":          "number",
		"float":            "number",
		"decimal":          "decimal",
		"regex":            "regex",
		"url":              "url",
		"boolean":          "checkbox",
		"date":             "date",
		"time":             "time",
		"datetime":         "datetime",
		"rich_text":        "rich_text",
		"raw_html":         "raw_html",
		"block_quote":      "struct",
		"struct.card":      "struct",
		"stream.gallery":   "stream",
		"choice.status":    "choice",
		"page_chooser":     "page_chooser",
		"document_chooser": "document_chooser",
		"image_chooser":    "image_chooser",
		"embed":            "embed",
	}
	for typeID, wantKind := range cases {
		b, ok := streamfield.LookupBlock(typeID)
		if !ok {
			t.Fatalf("block %q not registered", typeID)
		}
		v := streamfield.DescribeBlock(b)
		if v.Kind != wantKind {
			t.Errorf("block %q kind = %q, want %q", typeID, v.Kind, wantKind)
		}
		if v.Type != typeID || v.Label == "" {
			t.Errorf("block %q: view = %+v", typeID, v)
		}
	}

	q := streamfield.DescribeBlock(BlockQuoteBlock{})
	if len(q.Fields) != 2 || q.Fields[0].Kind != "textarea" || q.Fields[1].Kind != "text" {
		t.Errorf("block_quote fields = %+v", q.Fields)
	}

	sv := streamfield.DescribeBlock(structB)
	if len(sv.Fields) != 2 {
		t.Fatalf("struct fields = %+v", sv.Fields)
	}
	if sv.Fields[0].Block.Kind != "text" || sv.Fields[1].Block.Kind != "rich_text" {
		t.Errorf("struct nested blocks = %+v", sv.Fields)
	}

	sv2 := streamfield.DescribeBlock(streamB)
	if len(sv2.Allowed) != 2 || sv2.Allowed[0].Type != "image_chooser" || sv2.Allowed[1].Type != "char" {
		t.Errorf("stream allowed = %+v", sv2.Allowed)
	}

	for _, tt := range []struct {
		block               streamfield.Block
		icon, says, heading string
	}{
		{structB, "panel", "Title, Body", ""},
		{RegisterStructBlock("photo", StructField{Name: "image", Block: ImageChooserBlock{}}, StructField{Name: "alt_text", Block: CharBlock{}}), "image", "Image, alt text", ""},
		{RegisterStructBlock("two", StructField{Name: "left", Block: streamB}, StructField{Name: "right", Block: streamB}), "columns", "Left, right", ""},
		{RegisterStructBlock("link", StructField{Name: "text", Block: CharBlock{}}, StructField{Name: "to", Block: URLBlock{}}), "button", "Text, to", ""},
		{streamB, "list-tree", "Image, Short text", ""},
		{BlockQuoteBlock{}, "quote", "What somebody said, and who", "Text"},
		{choiceB, "list", "Draft, Live", "Values"},
		{RegisterMultipleChoiceBlock("days", ChoiceOption{Value: "sat", Label: "Saturday"}, ChoiceOption{Value: "sun", Label: "Sunday"}), "list-checks", "Saturday, Sunday", "Values"},
	} {
		if v := streamfield.DescribeBlock(tt.block); v.Icon != tt.icon || v.Description != tt.says || v.Category != tt.heading {
			t.Errorf("%s says %q, %q and %q, want %q, %q and %q", v.Type, v.Icon, v.Description, v.Category, tt.icon, tt.says, tt.heading)
		}
	}

	cv := streamfield.DescribeBlock(choiceB)
	if len(cv.Options) != 2 || cv.Options[0].Value != "draft" {
		t.Errorf("choice options = %+v", cv.Options)
	}

	fallback := streamfield.DescribeBlock(customBlock{Value: "x"})
	if fallback.Kind != "raw_json" || fallback.Type != "custom" {
		t.Errorf("fallback view = %+v", fallback)
	}
}

func TestStructFieldDefaults(t *testing.T) {
	streamfield.ResetBlocks()
	RegisterAll()
	defer streamfield.ResetBlocks()

	sv := RegisterStructBlock("struct.defaults",
		StructField{Name: "title", Block: CharBlock{}, Default: "Hello"},
		StructField{Name: "featured", Block: BooleanBlock{}, Default: true},
	)
	v := streamfield.DescribeBlock(sv)
	if len(v.Fields) != 2 {
		t.Fatalf("fields = %+v", v.Fields)
	}
	if v.Fields[0].Default != "Hello" {
		t.Errorf("title default = %v", v.Fields[0].Default)
	}
	if v.Fields[1].Default != true {
		t.Errorf("featured default = %v", v.Fields[1].Default)
	}

	// A block that stores an object takes its default in the full stored shape.
	sv2 := RegisterStructBlock("struct.payload",
		StructField{Name: "quote", Block: BlockQuoteBlock{}, Default: map[string]any{"content": "Hello", "citation": "World"}},
	)
	v2p := streamfield.DescribeBlock(sv2)
	if d, ok := v2p.Fields[0].Default.(map[string]any); !ok || d["content"] != "Hello" {
		t.Errorf("payload default = %v", v2p.Fields[0].Default)
	}

	// Registering calls the function too, so only the growth is checked.
	calls := 0
	fn := RegisterStructBlock("struct.fn",
		StructField{Name: "count", Block: IntegerBlock{}, Default: func() any { calls++; return int64(calls) }},
	)
	v1 := streamfield.DescribeBlock(fn)
	v2 := streamfield.DescribeBlock(fn)
	d1, _ := v1.Fields[0].Default.(int64)
	d2, _ := v2.Fields[0].Default.(int64)
	if d1+1 != d2 {
		t.Errorf("fn defaults not re-evaluated per description: %v, %v", d1, d2)
	}
}

func TestStructFieldBadDefaultsPanics(t *testing.T) {
	streamfield.ResetBlocks()
	RegisterAll()
	defer streamfield.ResetBlocks()
	cases := []struct {
		name  string
		field StructField
	}{
		{"wrong type", StructField{Name: "flag", Block: BooleanBlock{}, Default: "yes"}},
		{"invalid value", StructField{Name: "when", Block: DateBlock{}, Default: "not-a-date"}},
		{"chooser default", StructField{Name: "img", Block: ImageChooserBlock{}, Default: 7}},
	}
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic for %s default", c.name)
				}
			}()
			RegisterStructBlock("struct.bad_"+c.name, c.field)
		}()
	}
}

func TestASimpleFieldHasNoBlock(t *testing.T) {
	out, err := json.Marshal(streamfield.DescribeBlock(BlockQuoteBlock{}).Fields)
	if err != nil || strings.Contains(string(out), `"block"`) {
		t.Errorf("fields = %s, %v", out, err)
	}
}
