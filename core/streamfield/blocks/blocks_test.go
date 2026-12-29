package blocks_test

import (
	"context"
	"encoding/json"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type authorTestSnippet struct {
	ID uint `json:"id"`
}

func (authorTestSnippet) TableName() string                { return "author_snippets" }
func (authorTestSnippet) DisplayName() string              { return "Authors" }
func (authorTestSnippet) ListFields() []string             { return []string{"ID"} }
func (authorTestSnippet) SearchFields() []string           { return []string{"ID"} }
func (authorTestSnippet) EditFields() []snippet.FieldGroup { return nil }
func (authorTestSnippet) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (authorTestSnippet) Defaults() map[string]any         { return nil }

func setup(t *testing.T) {
	t.Helper()
	streamfield.ResetBlocks()
	blocks.RegisterAll()
}

// TestDecimalBlockAcceptsNumberAndString: the admin submits a JSON number, whose
// digits must not go through a float.
func TestDecimalBlockAcceptsNumberAndString(t *testing.T) {
	cases := []struct {
		stored string
		want   string
	}{
		{`{"value":20}`, "20"},
		{`{"value":19.99}`, "19.99"},
		{`{"value":19.990}`, "19.990"},
		{`{"value":-12.5}`, "-12.5"},
		{`{"value":"19.99"}`, "19.99"},
		{`{"value":""}`, ""},
		{`{"value":null}`, ""},
		{`{}`, ""},
	}
	for _, c := range cases {
		var b blocks.DecimalBlock
		if err := json.Unmarshal([]byte(c.stored), &b); err != nil {
			t.Errorf("%s: %v", c.stored, err)
			continue
		}
		if b.Value != c.want {
			t.Errorf("%s decoded to %q, want %q", c.stored, b.Value, c.want)
		}
		if err := b.Validate(); err != nil {
			t.Errorf("%s: %v", c.stored, err)
		}
	}

	var b blocks.DecimalBlock
	if err := json.Unmarshal([]byte(`{"value":"12.5.7"}`), &b); err != nil {
		t.Fatalf("string value: %v", err)
	}
	if err := b.Validate(); err == nil {
		t.Error("12.5.7 was accepted")
	}
}

func TestNumberBlockDecimalAcceptsNumber(t *testing.T) {
	setup(t)
	proto := blocks.RegisterNumberBlock("number.price", blocks.NumberDecimal, blocks.NumberParams{Min: blocks.F64(0)})
	if err := json.Unmarshal([]byte(`{"value":20}`), proto); err != nil {
		t.Fatalf("number value: %v", err)
	}
	if err := proto.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	out, err := streamfield.Render(context.Background(), proto)
	if err != nil {
		t.Fatal(err)
	}
	if out != "20" {
		t.Errorf("rendered %q, want %q", out, "20")
	}
}

func TestRegisterAll(t *testing.T) {
	setup(t)
	for _, name := range []string{
		"char", "text", "email", "integer", "float", "decimal", "regex",
		"url", "boolean", "date", "time", "datetime", "rich_text", "raw_html",
		"block_quote", "page_chooser", "document_chooser",
		"image_chooser", "embed",
	} {
		if _, ok := streamfield.LookupBlock(name); !ok {
			t.Errorf("missing block type %q", name)
		}
	}
}

func TestCharBlockMaxLength(t *testing.T) {
	setup(t)
	plain := blocks.CharBlock{Value: "abc"}
	if err := plain.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := blocks.CharBlock{Value: strings.Repeat("x", 201)} // default limit 200
	if err := bad.Validate(); err == nil {
		t.Error("default max length should be enforced")
	}
	ok := blocks.CharBlock{Value: "héllo", MaxLength: 5} // 5 runes
	if err := ok.Validate(); err != nil {
		t.Errorf("rune count should be used, got %v", err)
	}
	out, _ := bad.RenderPublic(context.Background())
	if string(out) != strings.Repeat("x", 201) {
		t.Errorf("render = %q", out)
	}
}

func TestFieldValidationTable(t *testing.T) {
	setup(t)
	cases := []struct {
		name    string
		b       streamfield.Block
		wantErr bool
	}{
		{"email ok", blocks.EmailBlock{Value: "a@b.co"}, false},
		{"email bad", blocks.EmailBlock{Value: "not-an-email"}, true},
		{"url absolute", blocks.URLBlock{Value: "https://example.com/x"}, false},
		{"url relative", blocks.URLBlock{Value: "/x"}, false},
		{"url javascript", blocks.URLBlock{Value: "javascript:alert(1)"}, true},
		{"date ok", blocks.DateBlock{Value: "2024-05-01"}, false},
		{"date bad", blocks.DateBlock{Value: "01/05/2024"}, true},
		{"time ok", blocks.TimeBlock{Value: "13:45"}, false},
		{"time with seconds", blocks.TimeBlock{Value: "13:45:09"}, false},
		{"time bad", blocks.TimeBlock{Value: "25:00"}, true},
		{"datetime ok", blocks.DateTimeBlock{Value: "2024-05-01T13:45:09Z"}, false},
		{"datetime bad", blocks.DateTimeBlock{Value: "yesterday"}, true},
		{"decimal ok", blocks.DecimalBlock{Value: "-12.5"}, false},
		{"decimal bad", blocks.DecimalBlock{Value: "12.5.7"}, true},
		{"regex fullmatch", blocks.RegexBlock{Pattern: `^\d+$`, Value: "42"}, false},
		{"regex no match", blocks.RegexBlock{Pattern: `\d+`, Value: "abc"}, true},
		{"regex matches one choice of two", blocks.RegexBlock{Pattern: `cat|dog`, Value: "catfish"}, true},
		{"regex bad pattern", blocks.RegexBlock{Pattern: `(`, Value: "x"}, true},
	}
	for _, c := range cases {
		err := c.b.Validate()
		if c.wantErr && err == nil {
			t.Errorf("%s: expected error", c.name)
		}
		if !c.wantErr && err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
	}
}

func TestRichTextSanitization(t *testing.T) {
	setup(t)
	b := blocks.RichTextBlock{HTML: `<p>ok</p><script>alert(1)</script><a href="javascript:x">bad</a>`}
	out, err := b.RenderPublic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "script") || strings.Contains(s, "javascript:") {
		t.Errorf("sanitization failed: %s", s)
	}
	if !strings.Contains(s, "<p>ok</p>") {
		t.Errorf("expected <p>ok</p> in %s", s)
	}
}

func TestBlockQuote(t *testing.T) {
	setup(t)
	b := blocks.BlockQuoteBlock{Content: "Words", Citation: "Someone"}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	out, _ := b.RenderPublic(context.Background())
	if !strings.Contains(string(out), "<blockquote>") || !strings.Contains(string(out), "Someone") {
		t.Errorf("render = %s", out)
	}
	empty := blocks.BlockQuoteBlock{Citation: "x"}
	if err := empty.Validate(); err == nil {
		t.Error("empty content should be invalid")
	}
}

func TestChoiceBlocksRegistered(t *testing.T) {
	setup(t)
	blocks.RegisterChoiceBlock("color",
		blocks.ChoiceOption{Value: "r", Label: "Red"},
		blocks.ChoiceOption{Value: "b", Label: "Blue"},
	)
	blocks.RegisterMultipleChoiceBlock("tags",
		blocks.ChoiceOption{Value: "a", Label: "Alpha"},
		blocks.ChoiceOption{Value: "b", Label: "Beta"},
	)

	proto, ok := streamfield.LookupBlock("color")
	if !ok {
		t.Fatal("color not registered")
	}
	if err := json.Unmarshal([]byte(`{"value":"r"}`), proto); err != nil {
		t.Fatal(err)
	}
	if err := proto.Validate(); err != nil {
		t.Errorf("valid choice rejected: %v", err)
	}
	out, err := streamfield.Render(context.Background(), proto)
	if err != nil || out != "Red" {
		t.Errorf("choice render = %q, %v", out, err)
	}

	bad, _ := streamfield.LookupBlock("color")
	_ = json.Unmarshal([]byte(`{"value":"g"}`), bad)
	if err := bad.Validate(); err == nil {
		t.Error("unknown choice value should be invalid")
	}

	multi, ok := streamfield.LookupBlock("tags")
	if !ok {
		t.Fatal("tags not registered")
	}
	_ = json.Unmarshal([]byte(`{"values":["a","b"]}`), multi)
	if err := multi.Validate(); err != nil {
		t.Errorf("valid multiple choice rejected: %v", err)
	}
	out2, err := streamfield.Render(context.Background(), multi)
	if err != nil || out2 != "Alpha, Beta" {
		t.Errorf("multiple render = %q, %v", out2, err)
	}
}

func TestStructBlock(t *testing.T) {
	setup(t)
	blocks.RegisterStructBlock("blog_card",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "published", Block: blocks.DateTimeBlock{}},
	)

	proto, ok := streamfield.LookupBlock("blog_card")
	if !ok {
		t.Fatal("blog_card not registered")
	}
	// Field values use the same wire format as their block type in a stream.
	raw := []byte(`{"title":{"value":"Hello"},"published":{"value":"2024-05-01T10:00:00Z"}}`)
	if err := json.Unmarshal(raw, proto); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := proto.Validate(); err != nil {
		t.Errorf("valid struct rejected: %v", err)
	}
	out, err := streamfield.Render(context.Background(), proto)
	if want := `<div class="blog_card"><div class="title">Hello</div><div class="published">2024-05-01T10:00:00Z</div></div>`; err != nil || string(out) != want {
		t.Errorf("a struct gives %s, %v", out, err)
	}

	bad, _ := streamfield.LookupBlock("blog_card")
	_ = json.Unmarshal([]byte(`{"title":{"value":"x"},"published":{"value":"nope"}}`), bad)
	if err := bad.Validate(); err == nil {
		t.Error("invalid datetime inside struct should fail")
	}

	// A field holding a single-value block is emitted bare.
	b, err := json.Marshal(proto)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"title":"Hello"`) || !strings.Contains(string(b), `"published":"2024-05-01T10:00:00Z"`) {
		t.Errorf("marshal = %s", b)
	}
}

func TestStreamBlock(t *testing.T) {
	setup(t)
	blocks.RegisterStreamBlock("body", blocks.CharBlock{}, blocks.RichTextBlock{})

	proto, ok := streamfield.LookupBlock("body")
	if !ok {
		t.Fatal("body not registered")
	}
	raw := []byte(`{"items":[{"type":"char","value":{"value":"Hi"}},{"type":"rich_text","value":{"html":"<p>Yo</p>"}}]}`)
	if err := json.Unmarshal(raw, proto); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := proto.Validate(); err != nil {
		t.Errorf("valid stream rejected: %v", err)
	}
	out, err := streamfield.Render(context.Background(), proto)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "Hi") || !strings.Contains(string(out), "<p>Yo</p>") {
		t.Errorf("stream render = %s", out)
	}

	bad, _ := streamfield.LookupBlock("body")
	_ = json.Unmarshal([]byte(`{"items":[{"type":"image","value":{"image_id":1}}]}`), bad)
	if err := bad.Validate(); err == nil {
		t.Error("disallowed block in stream should fail validation")
	}

	// The object shape above is read, the bare shape is written.
	b, err := json.Marshal(proto)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `{"type":"char","value":"Hi"}`) {
		t.Errorf("stream marshal = %s", b)
	}
}

func TestNestedPayloadsAreCanonical(t *testing.T) {
	setup(t)

	structBlock := blocks.RegisterStructBlock("card",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "quote", Block: blocks.BlockQuoteBlock{}},
	)
	raw := json.RawMessage(`{"title":{"value":"Hello"},"quote":{"content":"Q","citation":"c"}}`)
	want := `{"quote":{"content":"Q","citation":"c"},"title":"Hello"}`
	if got := string(streamfield.FlatPayload(structBlock, raw)); got != want {
		t.Errorf("struct payload = %s, want %s", got, want)
	}

	streamBlock := blocks.RegisterStreamBlock("callouts", blocks.CharBlock{}, blocks.RichTextBlock{})
	raw = json.RawMessage(`{"items":[{"type":"char","value":{"value":"Hi"}},{"type":"rich_text","value":{"html":"x"}}]}`)
	want = `{"items":[{"type":"char","value":"Hi"},{"type":"rich_text","value":"x"}]}`
	if got := string(streamfield.FlatPayload(streamBlock, raw)); got != want {
		t.Errorf("stream payload = %s, want %s", got, want)
	}

	outer := blocks.RegisterStructBlock("wrapper",
		blocks.StructField{Name: "card", Block: structBlock},
	)
	raw = json.RawMessage(`{"card":{"title":{"value":"Hi"},"quote":{"content":"Q","citation":"c"}}}`)
	want = `{"card":{"quote":{"content":"Q","citation":"c"},"title":"Hi"}}`
	if got := string(streamfield.FlatPayload(outer, raw)); got != want {
		t.Errorf("nested struct payload = %s, want %s", got, want)
	}
}

func TestChooserBlocks(t *testing.T) {
	setup(t)
	ctx := context.Background()

	p := blocks.PageChooserBlock{PageID: 7}
	if _, err := p.RenderPublic(ctx); err == nil {
		t.Error("page chooser without resolver should fail")
	}

	pageCtx := streamfield.WithResolvers(ctx, streamfield.Resolvers{Page: func(_ context.Context, id uint) (string, string, error) {
		return "/pages/" + itoa(id), "Fish & Chips", nil
	}})
	out, err := p.RenderPublic(pageCtx)
	if err != nil || string(out) != `<a class="page-link" href="/pages/7">Fish &amp; Chips</a>` {
		t.Errorf("page chooser render = %q, %v", out, err)
	}

	d := blocks.DocumentChooserBlock{DocumentID: 3}
	docCtx := streamfield.WithResolvers(ctx, streamfield.Resolvers{Document: func(_ context.Context, id uint) (string, string, error) {
		return "/media/doc.pdf", "Annual Report 2025", nil
	}})
	out2, err := d.RenderPublic(docCtx)
	if err != nil || !strings.Contains(string(out2), `href="/media/doc.pdf"`) || !strings.Contains(string(out2), `>Annual Report 2025</a>`) {
		t.Errorf("document chooser render = %q, %v", out2, err)
	}

	docCtx2 := streamfield.WithResolvers(ctx, streamfield.Resolvers{Document: func(_ context.Context, id uint) (string, string, error) {
		return "/media/doc.pdf", "", nil
	}})
	out2b, err := d.RenderPublic(docCtx2)
	if err != nil || !strings.Contains(string(out2b), `>Download document</a>`) {
		t.Errorf("document chooser fallback render = %q, %v", out2b, err)
	}

	img := blocks.ImageChooserBlock{ImageID: 9}
	imgCtx := streamfield.WithResolvers(ctx, streamfield.Resolvers{Media: func(context.Context, uint, string) (streamfield.Rendition, error) {
		return streamfield.Rendition{URL: "/media/9.jpg", Alt: "Alt from the media record"}, nil
	}})
	out3, err := img.RenderPublic(imgCtx)
	if err != nil || !strings.Contains(string(out3), `src="/media/9.jpg"`) || !strings.Contains(string(out3), `alt="Alt from the media record"`) {
		t.Errorf("image chooser render = %q, %v", out3, err)
	}

	ref := blocks.RegisterSnippetChooser("snippet_ref.author", authorTestSnippet{})
	v := streamfield.DescribeBlock(ref)
	if v.Kind != "snippet_chooser" || len(v.SnippetTypes) != 1 || v.SnippetTypes[0] != "author_snippets" {
		t.Errorf("snippet ref view = %+v", v)
	}

	sn, ok := streamfield.LookupBlock("snippet_ref.author")
	if !ok {
		t.Fatal("snippet_ref.author not registered")
	}
	if err := json.Unmarshal([]byte(`{"snippet_type":"author_snippets","snippet_id":2}`), sn); err != nil {
		t.Fatal(err)
	}
	snCtx := streamfield.WithResolvers(ctx, streamfield.Resolvers{Snippet: func(_ context.Context, typ string, id uint) (template.HTML, error) {
		return template.HTML(`<span>Author</span>`), nil
	}})
	out4, err := streamfield.Render(snCtx, sn)
	if err != nil || out4 != `<span>Author</span>` {
		t.Errorf("snippet ref render = %q, %v", out4, err)
	}

	wrongType, _ := streamfield.LookupBlock("snippet_ref.author")
	if err := json.Unmarshal([]byte(`{"snippet_type":"other","snippet_id":1}`), wrongType); err != nil {
		t.Fatal(err)
	}
	if err := wrongType.Validate(); err == nil {
		t.Error("snippet type outside the registered table should be invalid")
	}
	var renderedType string
	typeCtx := streamfield.WithResolvers(ctx, streamfield.Resolvers{Snippet: func(_ context.Context, typ string, _ uint) (template.HTML, error) {
		renderedType = typ
		return template.HTML(`<span>Author</span>`), nil
	}})
	if _, err := streamfield.Render(typeCtx, wrongType); err != nil || renderedType != "author_snippets" {
		t.Errorf("a stored snippet_type chose the renderer: %q, %v", renderedType, err)
	}

	for _, empty := range []string{`{}`, `{"snippet_type":"","snippet_id":0}`, `{"snippet_type":"author_snippets","snippet_id":0}`} {
		none, _ := streamfield.LookupBlock("snippet_ref.author")
		if err := json.Unmarshal([]byte(empty), none); err != nil {
			t.Fatal(err)
		}
		out, err := streamfield.Render(snCtx, none)
		if invalid := none.Validate(); invalid != nil || out != "" || err != nil {
			t.Errorf("an empty chooser %s: %v, renders %q, %v", empty, invalid, out, err)
		}
	}
}

func TestEmbedBlock(t *testing.T) {
	setup(t)
	yt := blocks.EmbedBlock{URL: "https://www.youtube.com/watch?v=abc123"}
	if err := yt.Validate(); err != nil {
		t.Fatal(err)
	}
	out, err := yt.RenderPublic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `<iframe`) || !strings.Contains(string(out), "youtube-nocookie.com/embed/abc123") {
		t.Errorf("embed render = %s", out)
	}

	plain := blocks.EmbedBlock{URL: "https://example.com/video"}
	out2, err := plain.RenderPublic(context.Background())
	if err != nil || strings.Contains(string(out2), "<iframe") {
		t.Errorf("unknown host should render a link, got %s", out2)
	}

	bad := blocks.EmbedBlock{URL: "notaurl"}
	if err := bad.Validate(); err == nil {
		t.Error("invalid embed URL should fail")
	}
}

func TestAStoredUnsafeURLIsRenderedAsText(t *testing.T) {
	setup(t)
	for _, b := range []streamfield.Block{
		blocks.URLBlock{Value: "javascript:alert(1)"},
		blocks.EmbedBlock{URL: "javascript:alert(1)"},
	} {
		out, err := streamfield.Render(context.Background(), b)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "<a") || strings.Contains(string(out), "href=") {
			t.Errorf("%T turned an invalid stored URL into a link: %s", b, out)
		}
	}
}

func TestAVideoPlaysFromEveryAddressThatPeopleCopy(t *testing.T) {
	const youtube, vimeo = "https://www.youtube-nocookie.com/embed/", "https://player.vimeo.com/video/"
	for address, want := range map[string]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                         youtube + "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?list=PL1&v=dQw4w9WgXcQ&t=1m30s":        youtube + "dQw4w9WgXcQ?start=90",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ":                           youtube + "dQw4w9WgXcQ",
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ&si=x":                  youtube + "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ?si=abc&t=43":                            youtube + "dQw4w9WgXcQ?start=43",
		"https://youtu.be/dQw4w9WgXcQ/":                                       youtube + "dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/a-b_c?feature=share":                  youtube + "a-b_c",
		"https://youtube.com/live/jfKfPfyJRdk?si=x":                           youtube + "jfKfPfyJRdk",
		"https://www.youtube.com/embed/dQw4w9WgXcQ?start=10&end=20":           youtube + "dQw4w9WgXcQ?start=10&end=20",
		"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ":                  youtube + "dQw4w9WgXcQ",
		"https://www.youtube.com/embed/videoseries?list=PL1":                  youtube + "videoseries?list=PL1",
		"https://www.youtube.com/@somebody":                                   "",
		"https://www.youtube.com/playlist?list=PL1":                           "",
		"https://www.youtube.com/watch?v=":                                    "",
		"https://www.youtube.com/watch?v=../x":                                "",
		"https://youtu.be/":                                                   "",
		"https://vimeo.com/76979871":                                          vimeo + "76979871",
		"https://www.vimeo.com/76979871/?share=copy#t=30s":                    vimeo + "76979871#t=30s",
		"https://vimeo.com/76979871/8272103f6e":                               vimeo + "76979871?h=8272103f6e",
		"https://vimeo.com/76979871/8272103f6e?share=copy":                    vimeo + "76979871?h=8272103f6e",
		"https://vimeo.com/76979871?h=8272103f6e":                             vimeo + "76979871?h=8272103f6e",
		"https://vimeo.com/channels/staffpicks/76979871":                      vimeo + "76979871",
		"https://vimeo.com/groups/shortfilms/videos/76979871":                 vimeo + "76979871",
		"https://vimeo.com/showcase/123/video/76979871":                       vimeo + "76979871",
		"https://vimeo.com/album/123/video/76979871":                          vimeo + "76979871",
		"https://vimeo.com/manage/videos/76979871":                            vimeo + "76979871",
		"https://player.vimeo.com/video/76979871":                             vimeo + "76979871",
		"https://player.vimeo.com/video/76979871?h=8272103f6e&title=0#t=1m2s": vimeo + "76979871?h=8272103f6e&title=0#t=1m2s",
		"https://vimeo.com/showcase/123":                                      "",
		"https://vimeo.com/event/123":                                         "",
		"https://vimeo.com/somebody":                                          "",
		"https://vimeo.com/":                                                  "",
		"ftp://vimeo.com/76979871":                                            "",
	} {
		if got := (blocks.EmbedBlock{URL: address}).Player(); got != want {
			t.Errorf("%s\nplays %q\nwant  %q", address, got, want)
		}
	}
}

func TestNumberBlockBounds(t *testing.T) {
	setup(t)
	rating := blocks.RegisterNumberBlock("number.rating", blocks.NumberInt, blocks.NumberParams{Min: blocks.F64(0), Max: blocks.F64(5)})
	price := blocks.RegisterNumberBlock("number.unit_price", blocks.NumberFloat, blocks.NumberParams{Min: blocks.F64(0), Step: blocks.F64(0.01)})

	cases := []struct {
		block streamfield.Block
		raw   string
		want  string // "" = valid; "unmarshal:" prefix = unmarshal must fail
	}{
		{rating, `{"value":4}`, ""},
		{rating, `{"value":7}`, "the maximum is 5"},
		{rating, `{"value":-1}`, "the minimum is 0"},
		{rating, `{"value":5.5}`, "unmarshal:is not a whole number"}, // non-integer fails at decode, like IntegerBlock
		{rating, `{"value":null}`, ""},
		{price, `{"value":12.99}`, ""},
		{price, `{"value":-0.5}`, "the minimum is 0"},
	}
	for _, c := range cases {
		b, ok := streamfield.LookupBlock(c.block.Type())
		if !ok {
			t.Fatalf("block %q not registered", c.block.Type())
		}
		uerr := json.Unmarshal([]byte(c.raw), b)
		if strings.HasPrefix(c.want, "unmarshal:") {
			sub := strings.TrimPrefix(c.want, "unmarshal:")
			if uerr == nil || !strings.Contains(uerr.Error(), sub) {
				t.Errorf("%s: %s want unmarshal error containing %q, got %v", c.block.Type(), c.raw, sub, uerr)
			}
			continue
		}
		if uerr != nil {
			t.Errorf("%s: unmarshal %s: %v", c.block.Type(), c.raw, uerr)
			continue
		}
		err := b.Validate()
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %s should validate, got %v", c.block.Type(), c.raw, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %s want error containing %q, got %v", c.block.Type(), c.raw, c.want, err)
		}
	}

	// Exact decimal: bounds apply to the string value, shape is checked too.
	dec := blocks.RegisterNumberBlock("number.dec_range", blocks.NumberDecimal, blocks.NumberParams{Min: blocks.F64(1)})
	b, _ := streamfield.LookupBlock(dec.Type())
	if err := json.Unmarshal([]byte(`{"value":"0.5"}`), b); err != nil {
		t.Fatal(err)
	}
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "the minimum is 1") {
		t.Errorf("decimal below min: got %v", err)
	}
	if err := json.Unmarshal([]byte(`{"value":"abc"}`), b); err != nil {
		t.Fatal(err)
	}
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "is not a number") {
		t.Errorf("decimal bad shape: got %v", err)
	}
}

func TestANumberThatNobodyFilledIn(t *testing.T) {
	setup(t)
	atLeastOne := blocks.NumberParams{Min: blocks.F64(1)}
	for _, tc := range []struct {
		number streamfield.Block
		zero   any // what a template gets
	}{
		{blocks.IntegerBlock{}, int64(0)},
		{blocks.FloatBlock{}, float64(0)},
		{blocks.DecimalBlock{}, ""},
		{blocks.RegisterNumberBlock("empty.int", blocks.NumberInt, atLeastOne), int64(0)},
		{blocks.RegisterNumberBlock("empty.float", blocks.NumberFloat, atLeastOne), float64(0)},
		{blocks.RegisterNumberBlock("empty.decimal", blocks.NumberDecimal, atLeastOne), ""},
	} {
		ctx, name := context.Background(), tc.number.Type()
		for _, stored := range []string{`null`, `{"value":null}`, ``} { // the last is a field that was added later
			if err := streamfield.ValidatePayload(tc.number, json.RawMessage(stored)); err != nil {
				t.Errorf("%s with %q: %v", name, stored, err)
			}
			b, err := streamfield.Decode(tc.number, json.RawMessage(stored))
			if err != nil {
				t.Fatal(err)
			}
			if out, err := streamfield.Render(ctx, b); out != "" || err != nil {
				t.Errorf("%s with %q shows %q, %v", name, stored, out, err)
			}
			if data, err := streamfield.Data(ctx, b); data != tc.zero || err != nil {
				t.Errorf("%s with %q is %T %v in a template, %v", name, stored, data, data, err)
			}
		}
		typed, err := streamfield.Decode(tc.number, json.RawMessage(`0`))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := streamfield.Render(ctx, typed); out != "0" || err != nil {
			t.Errorf("%s: a 0 that somebody typed shows %q, %v", name, out, err)
		}
		if err := typed.Validate(); (err != nil) != strings.HasPrefix(name, "empty.") {
			t.Errorf("%s: a 0 that somebody typed: %v", name, err)
		}
	}

	card := blocks.RegisterStructBlock("empty.card",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "stars", Block: blocks.IntegerBlock{}},
		blocks.StructField{Name: "price", Block: blocks.FloatBlock{}})
	for stored, want := range map[string]string{
		`{"title":"A","stars":null}`:           `<div class="card"><div class="title">A</div></div>`,
		`{"title":"A","stars":0,"price":null}`: `<div class="card"><div class="title">A</div><div class="stars">0</div></div>`,
	} {
		b, err := streamfield.Decode(card, json.RawMessage(stored))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := streamfield.Render(context.Background(), b); string(out) != want || err != nil {
			t.Errorf("%s shows %s, %v", stored, out, err)
		}
	}
}

func TestNumberBlockDescribe(t *testing.T) {
	setup(t)
	blocks.RegisterNumberBlock("number.rating", blocks.NumberInt, blocks.NumberParams{Min: blocks.F64(0), Max: blocks.F64(5)})
	// A fresh instance has to carry the registered params.
	nb, ok := streamfield.LookupBlock("number.rating")
	if !ok {
		t.Fatal("number.rating not registered")
	}
	b := streamfield.DescribeBlock(nb)
	if b.Kind != "number" || b.Type != "number.rating" {
		t.Fatalf("describe = %+v", b)
	}
	if b.Min == nil || *b.Min != 0 || b.Max == nil || *b.Max != 5 || b.Step == nil || *b.Step != 1 {
		t.Errorf("params = min %v max %v step %v, want 0, 5 and 1", b.Min, b.Max, b.Step)
	}
	if b.Label != "Rating" { // humanize takes the part after the last dot, like choice.category -> "Category"
		t.Errorf("label = %q", b.Label)
	}
}

func itoa(n uint) string {
	if n == 0 {
		return "0"
	}
	var sb [20]byte
	i := len(sb)
	for n > 0 {
		i--
		sb[i] = byte('0' + n%10)
		n /= 10
	}
	return string(sb[i:])
}

func TestDateTimeBlockTakesWhatTheAdminSends(t *testing.T) {
	for _, value := range []string{"2026-03-14T09:30:00", "2026-03-14T09:30", "2026-03-14T09:30:00Z"} {
		if err := (blocks.DateTimeBlock{Value: value}).Validate(); err != nil {
			t.Errorf("%s: %v", value, err)
		}
	}
}

func TestNestedBlocksKeepTheirSettings(t *testing.T) {
	setup(t)
	short := blocks.CharBlock{MaxLength: 3}
	for typeID, c := range map[string]struct {
		block          streamfield.Block
		fits, tooLarge string
	}{
		"struct.short": {blocks.RegisterStructBlock("struct.short", blocks.StructField{Name: "code", Block: short}), `{"code":"abc"}`, `{"code":"abcd"}`},
		"stream.short": {blocks.RegisterStreamBlock("stream.short", short), `{"items":[{"type":"char","value":"abc"}]}`, `{"items":[{"type":"char","value":"abcd"}]}`},
	} {
		if err := streamfield.ValidatePayload(c.block, json.RawMessage(c.fits)); err != nil {
			t.Errorf("%s: %v", typeID, err)
		}
		if err := streamfield.ValidatePayload(c.block, json.RawMessage(c.tooLarge)); err == nil {
			t.Errorf("%s: a text that is too long was accepted", typeID)
		}
	}
}

func TestRegexBlocks(t *testing.T) {
	setup(t)
	postcode := blocks.RegisterRegexBlock("text.postcode", `\d{5}`, "five digits")
	allowed := []streamfield.Block{postcode, blocks.RegexBlock{Pattern: "[A-Z]+"}}

	for _, tc := range []struct {
		name    string
		item    streamfield.TypedBlock
		refusal string
	}{
		{"named", streamfield.TypedBlock{Type: "text.postcode", Value: json.RawMessage(`"01001"`)}, ""},
		{"named, wrong", streamfield.TypedBlock{Type: "text.postcode", Value: json.RawMessage(`"0100"`)}, "five digits"},
		{"plain", streamfield.TypedBlock{Type: "regex", Value: json.RawMessage(`"ABC"`)}, ""},
		{"plain, wrong", streamfield.TypedBlock{Type: "regex", Value: json.RawMessage(`"abc"`)}, `“abc”`},
		{"its own pattern", streamfield.TypedBlock{Type: "regex", Value: json.RawMessage(`{"pattern":".*","value":"abc"}`)}, `“abc”`},
	} {
		b, err := streamfield.DecodeItem(allowed, tc.item)
		if err != nil {
			t.Fatal(err)
		}
		err = b.Validate()
		if (err != nil) != (tc.refusal != "") || err != nil && !strings.Contains(err.Error(), tc.refusal) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.refusal)
		}
		if stored, err := json.Marshal(b); err != nil || strings.Contains(string(stored), "attern") {
			t.Errorf("%s is stored as %s, %v", tc.name, stored, err)
		}
	}
	if meta := postcode.Meta(); meta.Label != "Postcode" || meta.Description != "five digits" {
		t.Errorf("meta = %+v", meta)
	}

	for name, pattern := range map[string]string{"text.broken": "(", "": "[a-z]"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a block with the name %q and the pattern %q was registered", name, pattern)
				}
			}()
			blocks.RegisterRegexBlock(name, pattern, "")
		}()
	}
}

func TestTheFieldsOfAStructMayStayEmpty(t *testing.T) {
	setup(t)
	chapter := blocks.RegisterStructBlock("chapter",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "film", Block: blocks.EmbedBlock{}},
		blocks.StructField{Name: "ship", Block: blocks.RegisterRegexBlock("ship", "[A-Z]{2}-[0-9]{4}", "")},
		blocks.StructField{Name: "quote", Block: blocks.BlockQuoteBlock{}},
		blocks.StructField{Name: "more", Block: blocks.URLBlock{}},
	)
	// As the form of a new block has them.
	untouched := json.RawMessage(`{"title":"One","film":"","ship":"","quote":{"content":"","citation":""},"more":""}`)
	b, err := streamfield.Decode(chapter, untouched)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Validate(); err != nil {
		t.Errorf("only a title: %v", err)
	}
	if out, err := streamfield.Render(context.Background(), b); err != nil || out != `<div class="chapter"><div class="title">One</div></div>` {
		t.Errorf("only a title is %s, %v", out, err)
	}
	for _, wrong := range []string{`{"film":"soon"}`, `{"ship":"HP"}`, `{"quote":{"content":"","citation":"Ada"}}`} {
		if err := streamfield.ValidatePayload(chapter, json.RawMessage(wrong)); err == nil {
			t.Errorf("%s is accepted", wrong)
		}
	}
}

func TestErrorsAreWrittenForEditors(t *testing.T) {
	setup(t)
	allowed := []streamfield.Block{
		blocks.CharBlock{MaxLength: 3}, blocks.EmailBlock{}, blocks.IntegerBlock{}, blocks.BooleanBlock{}, blocks.EmbedBlock{},
		blocks.RegisterNumberBlock("number.rating", blocks.NumberInt, blocks.NumberParams{Max: blocks.F64(5)}),
		blocks.RegisterNumberBlock("number.budget", blocks.NumberFloat, blocks.NumberParams{Min: blocks.F64(0.00001), Max: blocks.F64(2500000)}),
		blocks.RegisterStructBlock("struct.event", blocks.StructField{Name: "starts_on", Block: blocks.DateBlock{}}),
		blocks.RegisterStreamBlock("stream.links", blocks.URLBlock{}),
	}
	for _, tc := range []struct{ blockType, value, want string }{
		{"char", `"abcd"`, "block 2 (Short text): the text has 4 characters, and the maximum is 3"},
		{"email", `"ada"`, "block 2 (Email): “ada” is not an email address"},
		{"integer", `1.5`, "block 2 (Number): the value is not a whole number"},
		{"boolean", `"maybe"`, "block 2 (Yes or no): the value is of the wrong kind"},
		{"embed", `""`, "block 2 (Video): the URL is empty"},
		{"number.rating", `6`, "block 2 (Rating): the maximum is 5"},
		{"number.budget", `3000000`, "block 2 (Budget): the maximum is 2500000"},
		{"number.budget", `0`, "block 2 (Budget): the minimum is 0.00001"},
		{"number.rating", `2.5`, "block 2 (Rating): 2.5 is not a whole number"},
		{"struct.event", `{"starts_on":"soon"}`, "block 2 (Event): Starts on: “soon” is not a date such as 2026-01-31"},
		{"stream.links", `{"items":[{"type":"url","value":"news"}]}`, "block 2 (Links): block 1 (Web address): “news” is not a URL such as https://example.com or a path such as /news"},
		{"stream.links", `{"items":[{"type":"char","value":"a"}]}`, "block 2 (Links): block 1: the type “char” cannot be used here"},
		{"stream.links", `{"first":"/news","second":"/shop"}`, "block 2 (Links): the value is of the wrong kind"}, // it was a struct once
	} {
		items := []streamfield.TypedBlock{
			{Type: "char", Value: json.RawMessage(`"abc"`)},
			{Type: tc.blockType, Value: json.RawMessage(tc.value)},
		}
		if err := streamfield.ValidateItems(allowed, items); err == nil || err.Error() != tc.want {
			t.Errorf("%s %s: %v, want %s", tc.blockType, tc.value, err, tc.want)
		}
	}
	for _, empty := range []string{`{}`, `{"items":null}`, `{"items":[]}`, `[]`, `null`} {
		if err := streamfield.ValidatePayload(allowed[len(allowed)-1], json.RawMessage(empty)); err != nil {
			t.Errorf("a list with nothing in it, %s: %v", empty, err)
		}
	}
}

// A draft may have a block that is not finished. One that nobody can read is told of first.
func TestAnUnusableBlockIsToldOfFirst(t *testing.T) {
	setup(t)
	allowed := []streamfield.Block{
		blocks.BlockQuoteBlock{}, blocks.IntegerBlock{},
		blocks.RegisterStreamBlock("stream.links", blocks.URLBlock{}),
		blocks.RegisterStructBlock("struct.stop",
			blocks.StructField{Name: "link", Block: blocks.URLBlock{}},
			blocks.StructField{Name: "minutes", Block: blocks.IntegerBlock{}}),
	}
	const quote = `{"type":"block_quote","value":{"content":""}}`
	for _, tc := range []struct {
		items, want string
		unusable    bool
	}{
		{quote, "block 1 (Quote): the quote is empty", false},
		{quote + `,{"type":"stream.links","value":{"items":[{"type":"url","value":"news"}]}}`, "block 1 (Quote): the quote is empty", false},
		{quote + `,{"type":"gone","value":1}`, "block 2: the type “gone” cannot be used here", true},
		{quote + `,{"type":"integer","value":1.5}`, "block 2 (Number): the value is not a whole number", true},
		{`{"type":"stream.links","value":{"items":[{"type":"url","value":"news"},{"type":"gone","value":1}]}}`, "block 1 (Links): block 2: the type “gone” cannot be used here", true},
		{`{"type":"struct.stop","value":{"link":"news","minutes":3}}`, "block 1 (Stop): Link: “news” is not a URL such as https://example.com or a path such as /news", false},
		{`{"type":"struct.stop","value":{"link":"news","minutes":"three"}}`, "block 1 (Stop): Minutes: the value is not a whole number", true},
	} {
		var items []streamfield.TypedBlock
		if err := json.Unmarshal([]byte("["+tc.items+"]"), &items); err != nil {
			t.Fatal(err)
		}
		err := streamfield.ValidateItems(allowed, items)
		if err == nil || err.Error() != tc.want || streamfield.Unusable(err) != tc.unusable {
			t.Errorf("%s: %v, unusable: %v, want %s", tc.items, err, streamfield.Unusable(err), tc.want)
		}
	}
}

// harbourFestival has a field for a date, and no block for it.
type harbourFestival struct {
	Name string `json:"name"`
	Day  string `json:"day"`
}

func (harbourFestival) Type() string                                        { return "festival" }
func (harbourFestival) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{Label: "Festival"} }
func (harbourFestival) Validate() error                                     { return nil }
func (harbourFestival) RenderPublic(context.Context) (template.HTML, error) { return "", nil }
func (harbourFestival) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "struct", Fields: []streamfield.BlockField{{Name: "name", Label: "Name", Kind: "text"}, {Name: "day", Label: "On which day", Kind: "date"}}}
}

func TestADraftDoesNotTakeHalfADate(t *testing.T) {
	streamfield.ResetBlocks()
	t.Cleanup(streamfield.ResetBlocks)
	stop := blocks.RegisterStructBlock("stop", blocks.StructField{Name: "leaves_at", Block: blocks.TimeBlock{}}, blocks.StructField{Name: "note", Block: blocks.CharBlock{}})
	allowed := []streamfield.Block{blocks.CharBlock{}, blocks.DateBlock{}, blocks.TimeBlock{}, blocks.DateTimeBlock{}, stop, harbourFestival{}}
	for item, want := range map[string]string{
		`{"type":"date","value":"unfinished"}`:                        "block 1 (Date): the date is not complete",
		`{"type":"time","value":"unfinished"}`:                        "block 1 (Time): the time is not complete",
		`{"type":"datetime","value":"unfinished"}`:                    "block 1 (Date and time): the date or the time is not complete",
		`{"type":"stop","value":{"leaves_at":"unfinished"}}`:          "block 1 (Stop): Leaves at: the time is not complete",
		`{"type":"festival","value":{"name":"x","day":"unfinished"}}`: "block 1 (Festival): On which day: the date is not complete",
		`{"type":"char","value":"unfinished"}`:                        "",
		`{"type":"stop","value":{"note":"unfinished"}}`:               "",
		`{"type":"festival","value":{"name":"unfinished"}}`:           "",
		`{"type":"date","value":""}`:                                  "",
	} {
		var one streamfield.TypedBlock
		if err := json.Unmarshal([]byte(item), &one); err != nil {
			t.Fatal(err)
		}
		err := streamfield.ValidateItems(allowed, []streamfield.TypedBlock{one})
		if want == "" && err != nil || want != "" && (err == nil || err.Error() != want || !streamfield.Unusable(err)) {
			t.Errorf("%s: %v, unusable: %v, want %q", item, err, streamfield.Unusable(err), want)
		}
	}
}

var wordsBlocks []streamfield.Block

type wordsSchema struct{}

func (wordsSchema) Blocks() []streamfield.Block { return wordsBlocks }

func TestWordsOfAStream(t *testing.T) {
	setup(t)
	mode := blocks.RegisterChoiceBlock("words_mode", blocks.ChoiceOption{Value: "dark", Label: "Night mode"})
	tags := blocks.RegisterMultipleChoiceBlock("words_tags", blocks.ChoiceOption{Value: "wide", Label: "Wide"})
	hero := blocks.RegisterStructBlock("words_hero",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "mode", Block: mode},
		blocks.StructField{Name: "body", Block: blocks.RichTextBlock{}},
	)
	wordsBlocks = []streamfield.Block{hero, mode, tags, blocks.BlockQuoteBlock{}, blocks.RegisterStreamBlock("words_nested", hero, mode)}
	var s streamfield.Schema[wordsSchema]
	const value = `{"mode":"dark","body":"<p>and <b>welcome</b></p>","title":"Hello"}`
	stored := `{"items":[
		{"type":"words_hero","value":` + value + `},
		{"type":"words_mode","value":"dark"},
		{"type":"words_tags","value":["wide"]},
		{"type":"block_quote","value":{"citation":"Ada","content":"Quoted"}},
		{"type":"words_nested","value":{"items":[{"type":"words_mode","value":"dark"},{"type":"words_hero","value":` + value + `}]}},
		{"type":"gone","value":"Still here"}]}`
	if err := s.Scan(stored); err != nil {
		t.Fatal(err)
	}
	for range 5 { // Go walks a map in another order each time
		if got, want := s.Text(), "Hello and welcome Quoted Ada Hello and welcome Still here"; got != want {
			t.Errorf("the words are %q, want %q", got, want)
		}
	}
}

func TestPlainTextGoesIntoTheSearchAsItIs(t *testing.T) {
	setup(t)
	notice := blocks.RegisterStructBlock("words_notice", blocks.StructField{Name: "text", Block: blocks.TextBlock{}})
	wordsBlocks = []streamfield.Block{
		notice, blocks.TextBlock{}, blocks.RawHTMLBlock{}, blocks.RichTextBlock{}, blocks.RegisterStreamBlock("words_in", blocks.TextBlock{}),
	}
	const plain = `if a <b and c> d, children < 12 pay nothing &amp; so on`
	for stored, want := range map[string]string{
		`{"type":"text","value":"` + plain + `"}`:                                                      plain,
		`{"type":"words_notice","value":{"text":"` + plain + `"}}`:                                     plain,
		`{"type":"words_in","value":{"items":[{"type":"text","value":"` + plain + `"}]}}`:              plain,
		`{"type":"raw_html","value":"<p>5 &lt; 6 is <b>tr</b>ue</p><script>x()</script><p>&amp;</p>"}`: "5 < 6 is true &",
		`{"type":"rich_text","value":"<p>5 &lt; 6</p>"}`:                                               "5 < 6",
		`{"type":"gone","value":{"text":"<p class=\"x\">Still</p><script>x()</script>here < 12"}}`:     "Still here < 12",
	} {
		var s streamfield.Schema[wordsSchema]
		if err := s.Scan(`{"items":[` + stored + `]}`); err != nil {
			t.Fatal(err)
		}
		if got := s.Text(); got != want {
			t.Errorf("the words of %s\nare  %q\nwant %q", stored, got, want)
		}
	}
}

// A stream that is still being written can be shown without what cannot be saved yet.
func TestKeepValidLeavesOutUnfinishedBlocks(t *testing.T) {
	setup(t)
	keepSection = blocks.RegisterStreamBlock("keep.section", blocks.URLBlock{}, blocks.BlockQuoteBlock{})
	keepCard = blocks.RegisterStructBlock("keep.card",
		blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "link", Block: blocks.URLBlock{}},
		blocks.StructField{Name: "inner", Block: keepSection})
	const (
		bad   = `{"type":"url","value":"javascript:alert(1)"}`
		good  = `{"type":"url","value":"/ok"}`
		quote = `{"type":"block_quote","value":{"content":"Hi","citation":""}}`
		empty = `{"type":"block_quote","value":{"content":"","citation":""}}`
	)
	section := func(items string) string { return `{"type":"keep.section","value":{"items":[` + items + `]}}` }
	card := func(fields string) string { return `{"type":"keep.card","value":{` + fields + `}}` }
	for _, tc := range []struct{ given, want string }{
		{empty + "," + quote, quote},
		{bad + "," + good, good},
		{`{"type":"boolean","value":true},{"type":"nobody.knows","value":1}`, ""}, // not allowed here
		{section(bad + "," + good + `,{"type":"block_quote"}`), section(good)},
		{section(`{"type":"boolean","value":true}`), section("")},
		{card(`"title":"One","link":"javascript:alert(1)","more":5`), card(`"title":"One","more":5`)},
		{card(`"title":"One","inner":{"items":[` + bad + "," + quote + `]}`), card(`"title":"One","inner":{"items":[` + quote + `]}`)},
		{`{"type":"keep.card","value":"a text"},{"type":"keep.section","value":7}`, ""},
	} {
		var stream streamfield.Schema[keepBlocks]
		if err := json.Unmarshal([]byte(`{"items":[`+tc.given+`]}`), &stream); err != nil {
			t.Fatalf("%s: %v", tc.given, err)
		}
		stream.KeepValid()
		got, err := json.Marshal(stream)
		if err != nil {
			t.Fatal(err)
		}
		var is, should any
		_ = json.Unmarshal(got, &is)
		_ = json.Unmarshal([]byte(`{"items":[`+tc.want+`]}`), &should)
		if !reflect.DeepEqual(is, should) {
			t.Errorf("%s\nleaves %s\nwant   %s", tc.given, got, tc.want)
		}
		if err := stream.Validate(); err != nil {
			t.Errorf("%s leaves what cannot be saved: %v", tc.given, err)
		}
	}
}

func TestKeepKnownLeavesOutBlocksThatAreGone(t *testing.T) {
	setup(t)
	keepSection = blocks.RegisterStreamBlock("keep.section", blocks.URLBlock{})
	keepCard = blocks.RegisterStructBlock("keep.card", blocks.StructField{Name: "title", Block: blocks.CharBlock{}}, blocks.StructField{Name: "inner", Block: keepSection})
	const (
		gone = `{"type":"nobody.knows","value":{"a":1}}`
		bad  = `{"type":"url","value":"javascript:alert(1)"}` // whoever saves it learns what is wrong
	)
	section := func(items string) string { return `{"type":"keep.section","value":{"items":[` + items + `]}}` }
	card := func(items string) string {
		return `{"type":"keep.card","value":{"inner":{"items":[` + items + `]},"more":5,"title":"One"}}`
	}
	for _, tc := range []struct{ given, want string }{
		{gone + "," + bad, bad},
		{gone, ""},
		{section(bad + "," + gone), section(bad)},
		{card(gone + "," + bad), card(bad)},
		{`{"type":"keep.section","value":7}`, `{"type":"keep.section","value":7}`},
	} {
		var stream streamfield.Schema[keepBlocks]
		if err := json.Unmarshal([]byte(`{"items":[`+tc.given+`]}`), &stream); err != nil {
			t.Fatalf("%s: %v", tc.given, err)
		}
		stream.KeepKnown()
		if got, err := json.Marshal(stream); err != nil || string(got) != `{"items":[`+tc.want+`]}` {
			t.Errorf("%s\nleaves %s, %v\nwant   %s", tc.given, got, err, tc.want)
		}
	}
}

type keepBlocks struct{}

var keepSection, keepCard streamfield.Block

func (keepBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.BlockQuoteBlock{}, blocks.URLBlock{}, keepSection, keepCard}
}
