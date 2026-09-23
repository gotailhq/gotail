package streamfield_test

import (
	"context"
	"encoding/json"
	"html/template"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

// testSchema declares the allowed blocks for the schema under test.
type testSchema struct{}

func (testSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.CharBlock{}, blocks.RichTextBlock{}, blocks.BlockQuoteBlock{},
		blocks.EmailBlock{}, blocks.BooleanBlock{}, limitedBlock{},
	}
}

// limitedSchema declares a schema where limitedBlock has MinCount/MaxCount.
type limitedSchema struct{}

func (limitedSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{limitedBlock{}, blocks.BooleanBlock{}}
}

// limitedCharSchema declares a configured CharBlock, which is where a block's
// own settings (MaxLength) live now that a payload holds nothing but its value.
type limitedCharSchema struct{}

func (limitedCharSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{MaxLength: 5}}
}

type limitedBlock struct {
	Text string `json:"text"`
}

func (limitedBlock) Type() string { return "limited" }
func (b limitedBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Limited", MaxCount: 2, MinCount: 1}
}
func (b limitedBlock) Validate() error { return nil }
func (b limitedBlock) RenderPublic(context.Context) (template.HTML, error) {
	return template.HTML(b.Text), nil
}
func setupRegistry(t *testing.T) {
	t.Helper()
	streamfield.ResetBlocks()
	blocks.RegisterAll()
	streamfield.RegisterBlock(limitedBlock{})
}

func TestSchemaValueScanRoundTrip(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[testSchema]{}
	s.Items = []streamfield.TypedBlock{
		{Type: "char", Value: json.RawMessage(`{"value":"Hello"}`)},
		{Type: "rich_text", Value: json.RawMessage(`{"html":"<p>World</p>"}`)},
		{Type: "block_quote", Value: json.RawMessage(`{"content":"Quoted","citation":"me"}`)},
	}

	raw, err := s.Value()
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Items []streamfield.TypedBlock `json:"items"`
	}
	if err := json.Unmarshal(raw.([]byte), &wire); err != nil {
		t.Fatalf("Value() output not JSON: %v", err)
	}
	if len(wire.Items) != 3 || wire.Items[0].Type != "char" {
		t.Fatalf("wire = %+v", wire)
	}

	var s2 streamfield.Schema[testSchema]
	if err := s2.Scan(raw); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(s2.Items) != 3 {
		t.Fatalf("scanned items = %d", len(s2.Items))
	}

	out, err := s2.RenderPublic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Hello", "<p>World</p>", "Quoted", "me"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("rendered output missing %q: %s", want, out)
		}
	}
}

func TestSchemaRejectsDisallowedType(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[testSchema]{}
	if !s.Allowed("char") || s.Allowed("image_chooser") {
		t.Error("Allowed() check wrong")
	}

	raw := []byte(`{"items":[{"type":"image_chooser","value":{"image_id":1}}]}`)
	var s2 streamfield.Schema[testSchema]
	if err := s2.Scan(raw); err == nil {
		t.Error("Scan should reject disallowed block type")
	}

	s.Items = []streamfield.TypedBlock{{Type: "rich_text", Value: json.RawMessage(`{"html":"x"}`)}}
	// rich_text IS allowed by testSchema; use a truly disallowed one.
	s.Items = []streamfield.TypedBlock{{Type: "embed", Value: json.RawMessage(`{"url":"https://example.com"}`)}}
	if err := s.Validate(); err == nil {
		t.Error("Validate should reject disallowed block type")
	}
}

func TestSchemaBlockLevelValidation(t *testing.T) {
	setupRegistry(t)

	// Char over max length.
	s := streamfield.Schema[testSchema]{}
	s.Items = []streamfield.TypedBlock{{Type: "char", Value: json.RawMessage(`{"value":"aaaaaaaaaa","max_length":5}`)}}
	if err := s.Validate(); err == nil {
		t.Error("Validate should reject char over max_length")
	}

	// Invalid email.
	var s2 streamfield.Schema[testSchema]
	s2.Items = []streamfield.TypedBlock{{Type: "email", Value: json.RawMessage(`{"value":"not-an-email"}`)}}
	if err := s2.Validate(); err == nil {
		t.Error("Validate should reject invalid email")
	}
}

func TestSchemaMinMaxCounts(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[limitedSchema]{}
	s.Items = []streamfield.TypedBlock{{Type: "boolean", Value: json.RawMessage(`{"value":true}`)}}
	if err := s.Validate(); err == nil {
		t.Error("Validate should enforce MinCount=1 for limited block")
	}

	s.Items = []streamfield.TypedBlock{
		{Type: "limited", Value: json.RawMessage(`{"text":"a"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"b"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"c"}`)},
	}
	if err := s.Validate(); err == nil {
		t.Error("Validate should enforce MaxCount=2 for limited block")
	}

	s.Items = []streamfield.TypedBlock{{Type: "limited", Value: json.RawMessage(`{"text":"a"}`)}}
	if err := s.Validate(); err != nil {
		t.Errorf("valid counts rejected: %v", err)
	}
}

func TestSchemaAppendAndContent(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[testSchema]{}
	if err := s.Append(blocks.RichTextBlock{HTML: "<p>Hi</p>"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(blocks.BlockQuoteBlock{Content: "Q", Citation: "c"}); err != nil {
		t.Fatal(err)
	}
	if len(s.Items) != 2 || s.Items[0].Type != "rich_text" || s.Items[1].Type != "block_quote" {
		t.Fatalf("items = %+v", s.Items)
	}

	// Disallowed block types are rejected without mutating the stream.
	if err := s.Append(blocks.URLBlock{}); err == nil {
		t.Error("Append should reject disallowed block type")
	}
	if len(s.Items) != 2 {
		t.Errorf("rejected append changed items: %d", len(s.Items))
	}

	out := s.Content()
	for _, want := range []string{"<p>Hi</p>", "Q"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("Content() missing %q: %s", want, out)
		}
	}
}

func TestAllowedBlockTypes(t *testing.T) {
	setupRegistry(t)
	var s streamfield.Schema[testSchema]
	metas := s.AllowedBlockTypes()
	if len(metas) != 6 {
		t.Fatalf("metas = %+v", metas)
	}
	labels := map[string]bool{}
	for _, m := range metas {
		labels[m.Label] = true
	}
	for _, want := range []string{"Char", "Rich Text", "Block Quote", "Limited"} {
		if !labels[want] {
			t.Errorf("missing label %q in %v", want, labels)
		}
	}
}

// TestPayloadShapes covers the canonical stored shape: a block that holds a
// single value is stored bare, a block that holds several keeps its object, and
// a custom block is left alone. Payloads in the object shape — what rows held
// before the bare shape existed — are read and rewritten canonical.
func TestPayloadShapes(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[testSchema]{}
	s.Items = []streamfield.TypedBlock{
		{Type: "char", Value: json.RawMessage(`{"value":"Hello"}`)},
		{Type: "rich_text", Value: json.RawMessage(`{"html":"<p>World</p>"}`)},
		{Type: "block_quote", Value: json.RawMessage(`{"content":"Quoted","citation":"me"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"kept"}`)},
	}
	raw, err := s.Value()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"type":"char","value":"Hello"}`,
		`{"type":"rich_text","value":"\u003cp\u003eWorld\u003c/p\u003e"}`, // json.Marshal escapes HTML in a raw payload
		`{"type":"block_quote","value":{"content":"Quoted","citation":"me"}}`,
		`{"type":"limited","value":{"text":"kept"}}`,
	} {
		if !strings.Contains(string(raw.([]byte)), want) {
			t.Errorf("stored shape %s missing %s", raw, want)
		}
	}

	// The bare shape decodes and renders, and the schema's own items are left
	// as they were: canonicalising happens on the way out.
	var bare streamfield.Schema[testSchema]
	if err := bare.Scan([]byte(`{"items":[{"type":"char","value":"Hello"}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := string(bare.Items[0].Value); got != `"Hello"` {
		t.Errorf("scanned payload = %s", got)
	}
	if out := string(bare.Content()); !strings.Contains(out, "Hello") {
		t.Errorf("bare payload did not render: %s", out)
	}
	if got := string(s.Items[0].Value); got != `{"value":"Hello"}` {
		t.Errorf("Value() rewrote the schema's items: %s", got)
	}
}

// TestDeclaredPrototypeGovernsValidation covers the configuration that lives on
// the block instance the marker type declares: the payload carries the value, not
// the block's own settings.
func TestDeclaredPrototypeGovernsValidation(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[limitedCharSchema]{}
	s.Items = []streamfield.TypedBlock{{Type: "char", Value: json.RawMessage(`"too long"`)}}
	if err := s.Validate(); err == nil {
		t.Error("Validate should apply the declared CharBlock MaxLength")
	}

	s.Items = []streamfield.TypedBlock{{Type: "char", Value: json.RawMessage(`"ok"`)}}
	if err := s.Validate(); err != nil {
		t.Errorf("value within the declared MaxLength rejected: %v", err)
	}
}
