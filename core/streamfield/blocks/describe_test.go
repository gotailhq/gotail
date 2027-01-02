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

	cases := map[string]string{
		"char":             "text",
		"text":             "textarea",
		"email":            "email",
		"integer":          "number",
		"float":            "number",
		"decimal":          "decimal",
		"url":              "url",
		"boolean":          "checkbox",
		"date":             "date",
		"time":             "time",
		"datetime":         "datetime",
		"rich_text":        "rich_text",
		"raw_html":         "raw_html",
		"block_quote":      "struct",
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

	if q.Icon != "quote" || q.Description != "What somebody said, and who" || q.Category != "Text" {
		t.Errorf("a quote says %q, %q and %q", q.Icon, q.Description, q.Category)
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
