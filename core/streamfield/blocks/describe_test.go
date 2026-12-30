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

	sv2 := streamfield.DescribeBlock(streamB)
	if len(sv2.Allowed) != 2 || sv2.Allowed[0].Type != "image_chooser" || sv2.Allowed[1].Type != "char" {
		t.Errorf("stream allowed = %+v", sv2.Allowed)
	}

	for _, tt := range []struct {
		block               streamfield.Block
		icon, says, heading string
	}{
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

func TestASimpleFieldHasNoBlock(t *testing.T) {
	out, err := json.Marshal(streamfield.DescribeBlock(BlockQuoteBlock{}).Fields)
	if err != nil || strings.Contains(string(out), `"block"`) {
		t.Errorf("fields = %s, %v", out, err)
	}
}
