package streamfield_test

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

type testSchema struct{}

func (testSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.CharBlock{}, blocks.RichTextBlock{}, blocks.BlockQuoteBlock{},
		blocks.EmailBlock{}, blocks.BooleanBlock{}, limitedBlock{},
	}
}

type limitedSchema struct{}

func (limitedSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{limitedBlock{}, blocks.BooleanBlock{}}
}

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

	s := testutil.Blocks[testSchema]([]streamfield.TypedBlock{
		{Type: "char", Value: json.RawMessage(`{"value":"Hello"}`)},
		{Type: "rich_text", Value: json.RawMessage(`{"html":"<p>World</p>"}`)},
		{Type: "block_quote", Value: json.RawMessage(`{"content":"Quoted","citation":"me"}`)},
	}...)

	raw, err := s.Value()
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Items []streamfield.TypedBlock `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw.(string)), &wire); err != nil {
		t.Fatalf("Value() output not JSON: %v", err)
	}
	if len(wire.Items) != 3 || wire.Items[0].Type != "char" {
		t.Fatalf("wire = %+v", wire)
	}

	var s2 streamfield.Schema[testSchema]
	if err := s2.Scan(raw); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(s2.Blocks()) != 3 {
		t.Fatalf("scanned items = %d", len(s2.Blocks()))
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

func TestRemovedBlockTypeStillLoads(t *testing.T) {
	setupRegistry(t)

	s := streamfield.Schema[testSchema]{}
	if !s.Allowed("char") || s.Allowed("image_chooser") {
		t.Error("Allowed() check wrong")
	}

	raw := `{"items":[{"type":"gone","value":{"a":1}},{"type":"char","value":"Hi"},{"type":"limited","value":{"text":"."}}]}`
	if err := s.Scan(raw); err != nil {
		t.Fatal(err)
	}
	if stored, _ := s.Value(); stored != raw {
		t.Errorf("the content changed: %s", stored)
	}
	if out := s.HTML(); !strings.Contains(string(out), "Hi") {
		t.Errorf("content: %q", out)
	}
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("Validate: %v", err)
	}
}

func TestSchemaBlockLevelValidation(t *testing.T) {
	setupRegistry(t)

	s := testutil.Blocks[testSchema](streamfield.TypedBlock{Type: "char", Value: json.RawMessage(`{"value":"aaaaaaaaaa","max_length":5}`)})
	if err := s.Validate(); err == nil {
		t.Error("Validate should reject char over max_length")
	}

	s2 := testutil.Blocks[testSchema](streamfield.TypedBlock{Type: "email", Value: json.RawMessage(`{"value":"not-an-email"}`)})
	if err := s2.Validate(); err == nil {
		t.Error("Validate should reject invalid email")
	}
}

func TestSchemaMinMaxCounts(t *testing.T) {
	setupRegistry(t)

	s := testutil.Blocks[limitedSchema](streamfield.TypedBlock{Type: "boolean", Value: json.RawMessage(`{"value":true}`)})
	if err := s.Validate(); err == nil {
		t.Error("Validate should enforce MinCount=1 for limited block")
	}

	s = testutil.Blocks[limitedSchema]([]streamfield.TypedBlock{
		{Type: "limited", Value: json.RawMessage(`{"text":"a"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"b"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"c"}`)},
	}...)
	if err := s.Validate(); err == nil {
		t.Error("Validate should enforce MaxCount=2 for limited block")
	}

	s = testutil.Blocks[limitedSchema](streamfield.TypedBlock{Type: "limited", Value: json.RawMessage(`{"text":"a"}`)})
	if err := s.Validate(); err != nil {
		t.Errorf("valid counts rejected: %v", err)
	}
}

type cardWithColumn struct {
	Content streamfield.Schema[columnBlocks]
}

func (cardWithColumn) Type() string { return "card" }

type columnBlocks struct{}

func (columnBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{limitedBlock{}, blocks.URLBlock{}}
}

func TestCountsInAStreamInsideABlock(t *testing.T) {
	setupRegistry(t)
	column := blocks.RegisterStreamBlock("column", limitedBlock{}, blocks.URLBlock{})
	const item, bad = `{"type":"limited","value":{"text":"a"}}`, `{"type":"url","value":"javascript:x"}`
	for items, want := range map[string]string{
		"":                             "the number of “Limited” blocks is 0, and the minimum is 1",
		item:                           "",
		item + "," + item + "," + item: "the number of “Limited” blocks is 3, and the maximum is 2",
	} {
		content := `{"items":[` + items + `]}`
		if err := streamfield.ValidatePayload(column, json.RawMessage(content)); want == "" && err != nil || want != "" && (err == nil || err.Error() != want) {
			t.Errorf("%s: %v, want %s", content, err, want)
		}
		err := streamfield.ValidatePayload(cardWithColumn{}, json.RawMessage(`{"content":`+content+`}`))
		if want == "" && err != nil || want != "" && (err == nil || err.Error() != "Content: "+want) {
			t.Errorf("%s in a struct: %v, want %s", content, err, want)
		}

		// The preview shows what there is so far, whatever the number.
		part, ok := streamfield.ValidPart(column, json.RawMessage(strings.Replace(content, "]", ","+bad+"]", 1)))
		if items == "" {
			part, ok = streamfield.ValidPart(column, json.RawMessage(`{"items":[`+bad+`]}`))
		}
		if !ok || string(part) != content {
			t.Errorf("%s with a block that is not valid leaves %s, %v", content, part, ok)
		}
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
	if len(s.Blocks()) != 2 || s.Blocks()[0].Type() != "rich_text" || s.Blocks()[1].Type() != "block_quote" {
		t.Fatalf("blocks = %+v", s.Blocks())
	}

	if err := s.Append(blocks.URLBlock{}); err == nil {
		t.Error("Append should reject disallowed block type")
	}
	if len(s.Blocks()) != 2 {
		t.Errorf("rejected append changed items: %d", len(s.Blocks()))
	}
	s.Blocks()[0].(*blocks.RichTextBlock).HTML = "<p>Ho</p>"
	if err := s.Append(blocks.CharBlock{Value: "Hu"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Value(); len(s.Blocks()) != 3 || !strings.Contains(got.(string), "Ho") || !strings.Contains(got.(string), "Hu") || strings.Contains(got.(string), "Hi") {
		t.Errorf("after a change and another Append it is %v", got)
	}
	s.Blocks()[0].(*blocks.RichTextBlock).HTML = "<p>Hi</p>"

	out := s.HTML()
	for _, want := range []string{"<p>Hi</p>", "Q"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("HTML() missing %q: %s", want, out)
		}
	}
}

// TestPayloadShapes: a single value is stored bare, anything else keeps its object,
// and older rows that hold objects are still read.
func TestPayloadShapes(t *testing.T) {
	setupRegistry(t)

	s := testutil.Blocks[testSchema]([]streamfield.TypedBlock{
		{Type: "char", Value: json.RawMessage(`{"value":"Hello"}`)},
		{Type: "rich_text", Value: json.RawMessage(`{"html":"<p>World</p>"}`)},
		{Type: "block_quote", Value: json.RawMessage(`{"content":"Quoted","citation":"me"}`)},
		{Type: "limited", Value: json.RawMessage(`{"text":"kept"}`)},
	}...)
	raw, err := s.Value()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"type":"char","value":"Hello"}`,
		`{"type":"rich_text","value":"\u003cp\u003eWorld\u003c/p\u003e"}`, // json.Marshal escapes HTML in a raw payload
		`{"type":"block_quote","value":{"citation":"me","content":"Quoted"}}`,
		`{"type":"limited","value":{"text":"kept"}}`,
	} {
		if !strings.Contains(raw.(string), want) {
			t.Errorf("stored shape %s missing %s", raw, want)
		}
	}

	var bare streamfield.Schema[testSchema]
	if err := bare.Scan([]byte(`{"items":[{"type":"char","value":"Hello"}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := string(testutil.ItemsOf(bare)[0].Value); got != `"Hello"` {
		t.Errorf("scanned payload = %s", got)
	}
	if out := string(bare.HTML()); !strings.Contains(out, "Hello") {
		t.Errorf("bare payload did not render: %s", out)
	}
}

func TestDeclaredPrototypeGovernsValidation(t *testing.T) {
	setupRegistry(t)

	s := testutil.Blocks[limitedCharSchema](streamfield.TypedBlock{Type: "char", Value: json.RawMessage(`"too long"`)})
	if err := s.Validate(); err == nil {
		t.Error("Validate should apply the declared CharBlock MaxLength")
	}

	s = testutil.Blocks[limitedCharSchema](streamfield.TypedBlock{Type: "char", Value: json.RawMessage(`"ok"`)})
	if err := s.Validate(); err != nil {
		t.Errorf("value within the declared MaxLength rejected: %v", err)
	}
}

type brokenBlock struct{ limitedBlock }

func (brokenBlock) Type() string { return "broken" }
func (brokenBlock) RenderPublic(context.Context) (template.HTML, error) {
	return "", errors.New("no such image")
}

type brokenSchema struct{}

func (brokenSchema) Blocks() []streamfield.Block {
	return []streamfield.Block{limitedBlock{}, brokenBlock{}}
}

func TestOneFailingBlockLeavesTheRest(t *testing.T) {
	setupRegistry(t)
	item := func(blockType string) streamfield.TypedBlock {
		return streamfield.TypedBlock{Type: blockType, Value: json.RawMessage(`{"text":"ok "}`)}
	}
	s := testutil.Blocks[brokenSchema](item("limited"), item("broken"), item("removed"), item("limited"))
	if got := s.HTML(); got != "ok ok " {
		t.Errorf("content: %q", got)
	}
	_, err := s.RenderPublic(context.Background())
	if err == nil || !strings.Contains(err.Error(), "block 2 (broken): no such image") || !strings.Contains(err.Error(), "block 3 (removed)") {
		t.Errorf("error: %v", err)
	}
}

type linkSetting struct {
	Label string         `json:"label"`
	More  map[string]int `json:"more"`
}

// clientSetting cannot be copied as a whole.
type clientSetting struct {
	Headers map[string]string `json:"headers"`
	Client  *http.Client      `json:"client"`
}

type settingsBase struct {
	Inherited []string `json:"inherited"`
}

// settingsBlock has a setting of every kind that JSON writes into.
type settingsBlock struct {
	settingsBase
	Tags   map[string]string `json:"tags"`
	List   []string          `json:"list"`
	Link   *linkSetting      `json:"link"`
	Shop   clientSetting     `json:"shop"`
	Any    any               `json:"any"`
	Client *http.Client      `json:"client"`
	Source http.RoundTripper `json:"source"`
	Lock   *sync.Mutex       `json:"-"`
}

func (settingsBlock) Type() string                                        { return "settings" }
func (settingsBlock) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{Label: "Settings"} }
func (settingsBlock) Validate() error                                     { return nil }
func (settingsBlock) RenderPublic(context.Context) (template.HTML, error) { return "", nil }

type tagsBlock map[string]string

func (tagsBlock) Type() string                                        { return "tags" }
func (tagsBlock) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{Label: "Tags"} }
func (tagsBlock) Validate() error                                     { return nil }
func (tagsBlock) RenderPublic(context.Context) (template.HTML, error) { return "", nil }

func TestAStoredBlockDoesNotChangeTheSettingsOfTheNext(t *testing.T) {
	setupRegistry(t)
	settings := func() *settingsBlock {
		return &settingsBlock{
			settingsBase: settingsBase{Inherited: []string{"i", "j"}},
			Tags:         map[string]string{"a": "b"},
			List:         []string{"x", "y"},
			Link:         &linkSetting{Label: "home", More: map[string]int{"n": 1}},
			Shop:         clientSetting{Headers: map[string]string{"a": "b"}, Client: http.DefaultClient},
			Any:          &linkSetting{Label: "any"},
			Client:       http.DefaultClient,
			Source:       http.DefaultTransport,
			Lock:         &sync.Mutex{},
		}
	}
	registered := settings()
	streamfield.RegisterBlock(registered)
	const stored = `{"inherited":["1"],"tags":{"c":"d"},"list":["1"],"link":{"label":"shop","more":{"m":2}},"shop":{"headers":{"c":"d"}},"any":{"label":"other"}}`
	var readers sync.WaitGroup
	for range 50 { // as many visitors at once
		readers.Go(func() {
			for range 20 {
				b, err := streamfield.DecodeItem(nil, streamfield.TypedBlock{Type: "settings", Value: json.RawMessage(stored)})
				if err != nil {
					t.Error(err)
					return
				}
				got := b.(*settingsBlock)
				if len(got.Tags) != 2 || got.List[0] != "1" || got.Link.Label != "shop" || len(got.Shop.Headers) != 2 || got.Any.(*linkSetting).Label != "other" || got.Inherited[0] != "1" {
					t.Errorf("a stored block is read as %+v", got)
				}
				if got.Client != registered.Client || got.Shop.Client != registered.Client || got.Source != registered.Source || got.Lock != registered.Lock {
					t.Error("a client or a lock was copied")
				}
			}
		})
	}
	readers.Wait()
	want := settings()
	want.Lock = registered.Lock
	if !reflect.DeepEqual(registered, want) {
		t.Errorf("the settings are now %+v", registered)
	}

	tags := tagsBlock{"a": "b"}
	if _, err := streamfield.Decode(tags, json.RawMessage(`{"c":"d"}`)); err != nil || len(tags) != 1 {
		t.Errorf("a block that is a map has now %v, %v", tags, err)
	}
}

type benchCard struct {
	Title string
	Stars int `gotail:"min=1,max=5"`
	Look  look
}

type look string

func (look) Choices() []look { return []look{"a", "b"} }

func (benchCard) Type() string { return "bench.card" }
func (c benchCard) RenderPublic(context.Context) (template.HTML, error) {
	return template.HTML("<div>" + template.HTMLEscapeString(c.Title) + "</div>"), nil
}

// BenchmarkManyBlocks shows a page with 300 blocks. Each of them is a copy of a registered one.
func BenchmarkManyBlocks(b *testing.B) {
	streamfield.ResetBlocks()
	choice := blocks.RegisterChoiceBlock("bench.choice", blocks.ChoiceOption{Value: "a", Label: "A"}, blocks.ChoiceOption{Value: "b", Label: "B"})
	stars := blocks.RegisterNumberBlock("bench.stars", blocks.NumberInt, blocks.NumberParams{Min: blocks.F64(1), Max: blocks.F64(5)})
	allowed := []streamfield.Block{blocks.CharBlock{}, blocks.IntegerBlock{}, choice, stars, benchCard{}}
	var items []streamfield.TypedBlock
	for range 60 {
		items = append(items,
			streamfield.TypedBlock{Type: "char", Value: json.RawMessage(`"Hello"`)},
			streamfield.TypedBlock{Type: "integer", Value: json.RawMessage(`5`)},
			streamfield.TypedBlock{Type: "bench.choice", Value: json.RawMessage(`"a"`)},
			streamfield.TypedBlock{Type: "bench.stars", Value: json.RawMessage(`4`)},
			streamfield.TypedBlock{Type: "bench.card", Value: json.RawMessage(`{"title":"A","stars":3,"look":"b"}`)})
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := streamfield.RenderItems(context.Background(), allowed, items); err != nil {
			b.Fatal(err)
		}
	}
}
