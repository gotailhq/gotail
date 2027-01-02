package blocks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"testing"
	"time"

	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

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

func TestRegisterAll(t *testing.T) {
	setup(t)
	for _, name := range []string{
		"char", "text", "email", "integer", "float", "decimal",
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
	}
	for _, c := range cases {
		err := streamfield.Validate(c.b)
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

func TestNestedPayloadsAreCanonical(t *testing.T) {
	setup(t)

	type quoted struct {
		boxed
		Title string
		Quote blocks.BlockQuoteBlock
	}
	raw := json.RawMessage(`{"title":{"value":"Hello"},"quote":{"content":"Q","citation":"c"}}`)
	want := `{"quote":{"content":"Q","citation":"c"},"title":"Hello"}`
	if got := string(streamfield.FlatPayload(quoted{}, raw)); got != want {
		t.Errorf("struct payload = %s, want %s", got, want)
	}

	type callout struct {
		boxed
		Body streamfield.Schema[asides]
	}
	raw = json.RawMessage(`{"body":{"items":[{"type":"char","value":{"value":"Hi"}},{"type":"url","value":{"value":"/x"}}]}}`)
	want = `{"body":{"items":[{"type":"char","value":"Hi"},{"type":"url","value":"/x"}]}}`
	if got := string(streamfield.FlatPayload(callout{}, raw)); got != want {
		t.Errorf("stream payload = %s, want %s", got, want)
	}

	type wrapper struct {
		boxed
		Card quoted
	}
	raw = json.RawMessage(`{"card":{"title":{"value":"Hi"},"quote":{"content":"Q","citation":"c"}}}`)
	want = `{"card":{"quote":{"content":"Q","citation":"c"},"title":"Hi"}}`
	if got := string(streamfield.FlatPayload(wrapper{}, raw)); got != want {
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
		return fmt.Sprint("/pages/", id), "Fish & Chips", nil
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

func TestANumberThatNobodyFilledIn(t *testing.T) {
	setup(t)
	for _, tc := range []struct {
		number streamfield.Block
		zero   any // what a template gets
	}{
		{blocks.IntegerBlock{}, int64(0)},
		{blocks.FloatBlock{}, float64(0)},
		{blocks.DecimalBlock{}, ""},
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
		if err := streamfield.Validate(typed); err != nil {
			t.Errorf("%s: a 0 that somebody typed: %v", name, err)
		}
	}
}

func TestDateTimeBlockTakesWhatTheAdminSends(t *testing.T) {
	for _, value := range []string{"2026-03-14T09:30:00", "2026-03-14T09:30", "2026-03-14T09:30:00Z"} {
		if err := (blocks.DateTimeBlock{Value: value}).Validate(); err != nil {
			t.Errorf("%s: %v", value, err)
		}
	}
}

type coded struct {
	boxed
	Code blocks.CharBlock
}

type shortTexts struct{}

func (shortTexts) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{MaxLength: 3}}
}

type listsShort struct {
	boxed
	Texts streamfield.Schema[shortTexts]
}

func TestNestedBlocksKeepTheirSettings(t *testing.T) {
	setup(t)
	for name, c := range map[string]struct {
		block          streamfield.Block
		fits, tooLarge string
	}{
		"a field": {coded{Code: blocks.CharBlock{MaxLength: 3}}, `{"code":"abc"}`, `{"code":"abcd"}`},
		"a list":  {listsShort{}, `{"texts":{"items":[{"type":"char","value":"abc"}]}}`, `{"texts":{"items":[{"type":"char","value":"abcd"}]}}`},
	} {
		if err := streamfield.ValidatePayload(c.block, json.RawMessage(c.fits)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := streamfield.ValidatePayload(c.block, json.RawMessage(c.tooLarge)); err == nil {
			t.Errorf("%s: a text that is too long was accepted", name)
		}
	}
}

type event struct {
	StartsOn time.Time `gotail:"date"`
}

func (event) Type() string { return "struct.event" }

type stop struct {
	Link     *blocks.URLBlock
	Minutes  *int
	LeavesAt *time.Time `gotail:"time"`
	Note     *string
}

func (stop) Type() string { return "struct.stop" }

type review struct {
	Rating *int     `gotail:"max=5"`
	Budget *float64 `gotail:"min=0.00001,max=2500000"`
}

func (review) Type() string { return "struct.review" }

type webAddresses struct{}

func (webAddresses) Blocks() []streamfield.Block { return []streamfield.Block{blocks.URLBlock{}} }

type links struct {
	Links streamfield.Schema[webAddresses]
}

func (links) Type() string { return "struct.links" }

func TestErrorsAreWrittenForEditors(t *testing.T) {
	setup(t)
	allowed := []streamfield.Block{
		blocks.CharBlock{MaxLength: 3}, blocks.EmailBlock{}, blocks.IntegerBlock{}, blocks.BooleanBlock{}, blocks.EmbedBlock{},
		review{}, event{}, links{},
	}
	for _, tc := range []struct{ blockType, value, want string }{
		{"char", `"abcd"`, "block 2 (Short text): the text has 4 characters, and the maximum is 3"},
		{"email", `"ada"`, "block 2 (Email): “ada” is not an email address"},
		{"integer", `1.5`, "block 2 (Number): the value is not a whole number"},
		{"boolean", `"maybe"`, "block 2 (Yes or no): the value is of the wrong kind"},
		{"embed", `""`, "block 2 (Video): the URL is empty"},
		{"struct.review", `{"rating":6}`, "block 2 (Review): Rating: the maximum is 5"},
		{"struct.review", `{"budget":3000000}`, "block 2 (Review): Budget: the maximum is 2500000"},
		{"struct.review", `{"budget":0}`, "block 2 (Review): Budget: the minimum is 0.00001"},
		{"struct.review", `{"rating":2.5}`, "block 2 (Review): Rating: 2.5 is not a whole number"},
		{"struct.event", `{"starts_on":"soon"}`, "block 2 (Event): Starts On: “soon” is not a date such as 2026-01-31"},
		{"struct.links", `{"links":{"items":[{"type":"url","value":"news"}]}}`, "block 2 (Links): Links: block 1 (Web address): “news” is not a URL such as https://example.com or a path such as /news"},
		{"struct.links", `{"links":{"items":[{"type":"char","value":"a"}]}}`, "block 2 (Links): Links: block 1: the type “char” cannot be used here"},
		{"struct.links", `{"links":{"first":"/news","second":"/shop"}}`, "block 2 (Links): Links: the value is of the wrong kind"}, // it was a struct once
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
		if err := streamfield.ValidatePayload(links{}, json.RawMessage(`{"links":`+empty+`}`)); err != nil {
			t.Errorf("a list with nothing in it, %s: %v", empty, err)
		}
	}
}

// A draft may have a block that is not finished. One that nobody can read is told of first.
func TestAnUnusableBlockIsToldOfFirst(t *testing.T) {
	setup(t)
	allowed := []streamfield.Block{
		blocks.BlockQuoteBlock{}, blocks.IntegerBlock{}, links{}, stop{},
	}
	const quote = `{"type":"block_quote","value":{"content":""}}`
	for _, tc := range []struct {
		items, want string
		unusable    bool
	}{
		{quote, "block 1 (Quote): the quote is empty", false},
		{quote + `,{"type":"struct.links","value":{"links":{"items":[{"type":"url","value":"news"}]}}}`, "block 1 (Quote): the quote is empty", false},
		{quote + `,{"type":"gone","value":1}`, "block 2: the type “gone” cannot be used here", true},
		{quote + `,{"type":"integer","value":1.5}`, "block 2 (Number): the value is not a whole number", true},
		{`{"type":"struct.links","value":{"links":{"items":[{"type":"url","value":"news"},{"type":"gone","value":1}]}}}`, "block 1 (Links): Links: block 2: the type “gone” cannot be used here", true},
		{`{"type":"struct.stop","value":{"link":"news","minutes":3}}`, "block 1 (Stop): Link: “news” is not a URL such as https://example.com or a path such as /news", false},
		{`{"type":"struct.stop","value":{"link":"news","minutes":"three"}}`, `block 1 (Stop): Minutes: "three" is not a whole number`, true},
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
	allowed := []streamfield.Block{blocks.CharBlock{}, blocks.DateBlock{}, blocks.TimeBlock{}, blocks.DateTimeBlock{}, stop{}, harbourFestival{}}
	for item, want := range map[string]string{
		`{"type":"date","value":"unfinished"}`:                        "block 1 (Date): the date is not complete",
		`{"type":"time","value":"unfinished"}`:                        "block 1 (Time): the time is not complete",
		`{"type":"datetime","value":"unfinished"}`:                    "block 1 (Date and time): the date or the time is not complete",
		`{"type":"struct.stop","value":{"leaves_at":"unfinished"}}`:   "block 1 (Stop): Leaves At: the time is not complete",
		`{"type":"festival","value":{"name":"x","day":"unfinished"}}`: "block 1 (Festival): On which day: the date is not complete",
		`{"type":"char","value":"unfinished"}`:                        "",
		`{"type":"struct.stop","value":{"note":"unfinished"}}`:        "",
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

type shade string

func (shade) Choices() []shade { return []shade{"dark"} }

type hero struct {
	Title string
	Mode  shade
	Body  richtext.RichText
}

func (hero) Type() string { return "words_hero" }

type looks struct {
	Mode shade
	Tags []shade
}

func (looks) Type() string { return "words_looks" }

type wordsWithin struct{}

func (wordsWithin) Blocks() []streamfield.Block {
	return []streamfield.Block{hero{}, looks{}, blocks.TextBlock{}}
}

type wordsInside struct {
	In streamfield.Schema[wordsWithin]
}

func (wordsInside) Type() string { return "words_inside" }

type notice struct {
	Text string `gorm:"type:text"`
}

func (notice) Type() string { return "words_notice" }

func TestWordsOfAStream(t *testing.T) {
	setup(t)
	wordsBlocks = []streamfield.Block{hero{}, looks{}, blocks.BlockQuoteBlock{}, wordsInside{}}
	var s streamfield.Schema[wordsSchema]
	const value = `{"mode":"dark","body":"<p>and <b>welcome</b></p>","title":"Hello"}`
	stored := `{"items":[
		{"type":"words_hero","value":` + value + `},
		{"type":"words_looks","value":{"mode":"dark","tags":["dark"]}},
		{"type":"block_quote","value":{"citation":"Ada","content":"Quoted"}},
		{"type":"words_inside","value":{"in":{"items":[{"type":"words_looks","value":{"mode":"dark"}},{"type":"words_hero","value":` + value + `}]}}},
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
	wordsBlocks = []streamfield.Block{
		notice{}, blocks.TextBlock{}, blocks.RawHTMLBlock{}, blocks.RichTextBlock{}, wordsInside{},
	}
	const plain = `if a <b and c> d, children < 12 pay nothing &amp; so on`
	for stored, want := range map[string]string{
		`{"type":"text","value":"` + plain + `"}`:                                                      plain,
		`{"type":"words_notice","value":{"text":"` + plain + `"}}`:                                     plain,
		`{"type":"words_inside","value":{"in":{"items":[{"type":"text","value":"` + plain + `"}]}}}`:   plain,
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
	const (
		bad   = `{"type":"url","value":"javascript:alert(1)"}`
		good  = `{"type":"url","value":"/ok"}`
		quote = `{"type":"block_quote","value":{"content":"Hi","citation":""}}`
		empty = `{"type":"block_quote","value":{"content":"","citation":""}}`
	)
	card := func(fields string) string { return `{"type":"keep.card","value":{` + fields + `}}` }
	for _, tc := range []struct{ given, want string }{
		{empty + "," + quote, quote},
		{bad + "," + good, good},
		{`{"type":"boolean","value":true},{"type":"nobody.knows","value":1}`, ""}, // not allowed here
		{card(`"title":"One","link":"javascript:alert(1)","more":5`), card(`"title":"One","more":5`)},
		{card(`"title":"One","inner":{"items":[` + bad + "," + quote + `]}`), card(`"title":"One","inner":{"items":[` + quote + `]}`)},
		{card(`"title":"One","inner":{"items":[` + bad + "," + good + `,{"type":"block_quote"}]}`), card(`"title":"One","inner":{"items":[` + good + `]}`)},
		{card(`"title":"One","inner":{"items":[{"type":"boolean","value":true}]}`), card(`"title":"One","inner":{"items":[]}`)},
		{`{"type":"keep.card","value":"a text"},{"type":"keep.card","value":7}`, ""},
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
	const (
		gone = `{"type":"nobody.knows","value":{"a":1}}`
		bad  = `{"type":"url","value":"javascript:alert(1)"}` // whoever saves it learns what is wrong
	)
	card := func(items string) string {
		return `{"type":"keep.card","value":{"inner":{"items":[` + items + `]},"more":5,"title":"One"}}`
	}
	for _, tc := range []struct{ given, want string }{
		{gone + "," + bad, bad},
		{gone, ""},
		{card(gone + "," + bad), card(bad)},
		{`{"type":"keep.card","value":7}`, `{"type":"keep.card","value":7}`},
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

func (keepBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.BlockQuoteBlock{}, blocks.URLBlock{}, keepCard{}}
}

type keepCard struct {
	Title string
	Link  *blocks.URLBlock
	Inner streamfield.Schema[keepParts]
}

func (keepCard) Type() string { return "keep.card" }

type keepParts struct{}

func (keepParts) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.URLBlock{}, blocks.BlockQuoteBlock{}}
}
