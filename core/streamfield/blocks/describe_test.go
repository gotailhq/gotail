package blocks

import (
	"context"
	"html/template"
	"testing"

	"github.com/a-h/templ"
	"github.com/gotailhq/gotail/core/streamfield"
)

// customBlock is a block without a Describer: it must fall back to raw_json.
type customBlock struct{ Value string `json:"value"` }

func (b customBlock) Type() string                                    { return "custom" }
func (b customBlock) Meta() streamfield.BlockMeta                     { return streamfield.BlockMeta{Label: "Custom", Category: "Field"} }
func (b customBlock) Validate() error                               { return nil }
func (b customBlock) RenderPublic(_ context.Context) (template.HTML, error) { return "", nil }
func (b customBlock) AdminForm() templ.Component                           { panic("unused") }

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
		"char":            "text",
		"text":            "textarea",
		"email":           "email",
		"integer":         "number",
		"float":           "number",
		"decimal":         "number",
		"regex":           "regex",
		"url":             "url",
		"boolean":         "checkbox",
		"date":            "date",
		"time":            "time",
		"datetime":        "datetime",
		"rich_text":       "rich_text",
		"raw_html":        "raw_html",
		"block_quote":     "struct",
		"struct.card":     "struct",
		"stream.gallery":  "stream",
		"choice.status":   "choice",
		"page_chooser":    "page_chooser",
		"document_chooser": "document_chooser",
		"image_chooser":   "image_chooser",
		"snippet_chooser": "snippet_chooser",
		"embed":           "embed",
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

	// block_quote has simple (non-nested) fields.
	q := streamfield.DescribeBlock(BlockQuoteBlock{})
	if len(q.Fields) != 2 || q.Fields[0].Kind != "textarea" || q.Fields[1].Kind != "text" {
		t.Errorf("block_quote fields = %+v", q.Fields)
	}

	// struct block fields carry nested block descriptions.
	sv := streamfield.DescribeBlock(structB)
	if len(sv.Fields) != 2 {
		t.Fatalf("struct fields = %+v", sv.Fields)
	}
	if sv.Fields[0].Block.Kind != "text" || sv.Fields[1].Block.Kind != "rich_text" {
		t.Errorf("struct nested blocks = %+v", sv.Fields)
	}

	// stream block lists its allowed types (sorted by type id).
	sv2 := streamfield.DescribeBlock(streamB)
	if len(sv2.Allowed) != 2 || sv2.Allowed[0].Type != "char" || sv2.Allowed[1].Type != "image_chooser" {
		t.Errorf("stream allowed = %+v", sv2.Allowed)
	}

	// choice block carries its options.
	cv := streamfield.DescribeBlock(choiceB)
	if len(cv.Options) != 2 || cv.Options[0].Value != "draft" {
		t.Errorf("choice options = %+v", cv.Options)
	}

	// Blocks without a Describer fall back to raw_json.
	fallback := streamfield.DescribeBlock(customBlock{Value: "x"})
	if fallback.Kind != "raw_json" || fallback.Type != "custom" {
		t.Errorf("fallback view = %+v", fallback)
	}
}

func TestStructFieldDefaults(t *testing.T) {
	streamfield.ResetBlocks()
	RegisterAll()
	defer streamfield.ResetBlocks()

	// Bare values are wrapped into the block's stored shape (what is served
	// and what would be saved), e.g. Default: true becomes {"value": true}.
	sv := RegisterStructBlock("struct.defaults",
		StructField{Name: "title", Block: CharBlock{}, Default: "Hello"},
		StructField{Name: "featured", Block: BooleanBlock{}, Default: true},
	)
	v := streamfield.DescribeBlock(sv)
	if len(v.Fields) != 2 {
		t.Fatalf("fields = %+v", v.Fields)
	}
	if d, ok := v.Fields[0].Default.(map[string]any); !ok || d["value"] != "Hello" {
		t.Errorf("title default = %v", v.Fields[0].Default)
	}
	if d, ok := v.Fields[1].Default.(map[string]any); !ok || d["value"] != true {
		t.Errorf("featured default = %v", v.Fields[1].Default)
	}

	// Blocks without a single raw key take defaults in their full stored JSON
	// shape (the map form passes through unchanged).
	sv2 := RegisterStructBlock("struct.payload",
		StructField{Name: "quote", Block: BlockQuoteBlock{}, Default: map[string]any{"content": "Hello", "citation": "World"}},
	)
	v2p := streamfield.DescribeBlock(sv2)
	if d, ok := v2p.Fields[0].Default.(map[string]any); !ok || d["content"] != "Hello" {
		t.Errorf("payload default = %v", v2p.Fields[0].Default)
	}

	// func() any defaults are resolved per description (dynamic): each
	// DescribeBlock re-evaluates the function. (Registration also evaluates
	// once for validation, so only relative growth is asserted.)
	calls := 0
	fn := RegisterStructBlock("struct.fn",
		StructField{Name: "count", Block: IntegerBlock{}, Default: func() any { calls++; return int64(calls) }},
	)
	v1 := streamfield.DescribeBlock(fn)
	v2 := streamfield.DescribeBlock(fn)
	d1, _ := v1.Fields[0].Default.(map[string]any)
	d2, _ := v2.Fields[0].Default.(map[string]any)
	if d1["value"].(int64)+1 != d2["value"].(int64) {
		t.Errorf("fn defaults not re-evaluated per description: %v, %v", d1["value"], d2["value"])
	}
}

// TestStructFieldBadDefaultsPanics ensures a misconfigured default fails fast
// at registration: wrong type, invalid value, and chooser fields.
func TestStructFieldBadDefaultsPanics(t *testing.T) {
	streamfield.ResetBlocks()
	RegisterAll()
	defer streamfield.ResetBlocks()
	cases := []struct {
		name  string
		field StructField
	}{
		// A bare value of the wrong Go type fails the shape check.
		{"wrong type", StructField{Name: "flag", Block: BooleanBlock{}, Default: "yes"}},
		// Right type, but the value fails the block's own validation.
		{"invalid value", StructField{Name: "when", Block: DateBlock{}, Default: "not-a-date"}},
		// Chooser fields must not take defaults at all.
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
