package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type testRef struct{}

func (testRef) TableName() string                { return "test_refs" }
func (testRef) DisplayName() string              { return "Test Refs" }
func (testRef) ListFields() []string             { return nil }
func (testRef) SearchFields() []string           { return nil }
func (testRef) EditFields() []snippet.FieldGroup { return nil }
func (testRef) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (testRef) Defaults() map[string]any         { return nil }

type anyBlock struct{}

func (anyBlock) Blocks() []streamfield.Block { return nil }

type controlsFixture struct {
	Name       string                       `json:"name" label:"Full name" help:"As printed"`
	Bio        string                       `gorm:"type:text"`
	Summary    richtext.RichText            `json:"summary"`
	HeroImage  media.ImageRef               `json:"hero_image"`
	Attachment *media.DocumentRef           `json:"attachment"`
	AuthorCard snippet.Ref[testRef]         `json:"author_card"`
	Body       streamfield.Schema[anyBlock] `json:"body"`
	Price      float64                      `json:"price" gotail:"min=0, max=10,step=0.01"`
	Logo       *media.ImageRef              `json:"logo" gotail:"formats=SVG|jpg"`
	Menu       *media.DocumentRef           `json:"menu" gotail:"formats=pdf"`
}

func TestModelFieldsPicksTheControl(t *testing.T) {
	doc := media.DocumentRef(3)
	fields := modelFields(&controlsFixture{
		Name: "Ada", Bio: "b", Summary: "<p>hi</p>", HeroImage: 7, Attachment: &doc, AuthorCard: 4, Price: 1.25,
	})
	want := []struct {
		name, goName, kind, value string
		required                  bool
	}{
		{"name", "Name", "text", "Ada", true},
		{"Bio", "Bio", "textarea", "b", true},
		{"summary", "Summary", "rich_text", "<p>hi</p>", true},
		{"hero_image", "HeroImage", "image", "7", true},
		{"attachment", "Attachment", "document", "3", false},
		{"author_card", "AuthorCard", "snippet", "4", true},
		{"body", "Body", "stream", `{"items":[]}`, false},
		{"price", "Price", "number", "1.25", true},
		{"logo", "Logo", "image", "", false},
		{"menu", "Menu", "document", "", false},
	}
	if len(fields) != len(want) {
		t.Fatalf("%d fields, want %d", len(fields), len(want))
	}
	for i, w := range want {
		f := fields[i]
		if f.Name != w.name || f.GoName != w.goName || f.Kind != w.kind || f.Value != w.value || f.Required != w.required {
			t.Errorf("field %d = %+v, want %+v", i, f, w)
		}
	}
	if fields[0].Label != "Full name" || fields[0].HelpText != "As printed" || fields[3].Label != "Hero Image" {
		t.Errorf("labels = %q, %q, %q", fields[0].Label, fields[0].HelpText, fields[3].Label)
	}
	if fields[5].SnippetTable != "test_refs" {
		t.Errorf("snippet table = %q", fields[5].SnippetTable)
	}
	if fields[6].AllowedBlocks == nil {
		t.Error("a stream without blocks has no list of them")
	}
	if p := fields[7]; *p.MinValue != 0 || *p.MaxValue != 10 || *p.Step != 0.01 {
		t.Errorf("price bounds = %v %v %v", p.MinValue, p.MaxValue, p.Step)
	}
	for i, want := range map[int]string{3: "png,jpeg,gif,webp", 4: "", 8: "svg,jpeg", 9: "pdf"} { // an SVG has to be asked for
		if got := strings.Join(fields[i].Formats, ","); got != want {
			t.Errorf("%s takes %q, want %q", fields[i].Name, got, want)
		}
	}
}

func TestSetFieldsReadsReferences(t *testing.T) {
	m := controlsFixture{HeroImage: 1}
	err := setFields(&m, map[string]string{"hero_image": "", "attachment": "9", "author_card": "4"}, nil, toPublish)
	if err != nil {
		t.Fatal(err)
	}
	if m.HeroImage != 0 || *m.Attachment != 9 || m.AuthorCard != 4 {
		t.Errorf("stored %+v", m)
	}
	if err := setFields(&m, map[string]string{"hero_image": "x"}, nil, toPublish); err == nil {
		t.Error("a reference that is not an id was accepted")
	}
}

type quotes struct{}

func (quotes) Blocks() []streamfield.Block { return []streamfield.Block{blocks.BlockQuoteBlock{}} }

// strictStream has a rule of the project's own.
type strictStream struct{ streamfield.Schema[quotes] }

func (s strictStream) Validate() error {
	if raw, _ := json.Marshal(s.Schema); strings.Contains(string(raw), "forbidden") {
		return errors.New("this word is not allowed")
	}
	return s.Schema.Validate()
}

func quote(text string) string {
	return `{"type":"block_quote","value":{"content":"` + text + `","citation":""}}`
}

func TestAPreviewKeepsTheRulesOfAProject(t *testing.T) {
	m := struct {
		Body strictStream `json:"body"`
	}{}
	for _, text := range []string{"fine", "forbidden"} {
		showFields(&m, map[string]string{"body": `{"items":[` + quote("") + "," + quote(text) + `]}`})
	}
	if len(m.Body.Blocks()) != 1 || m.Body.Blocks()[0].(*blocks.BlockQuoteBlock).Content != "fine" {
		t.Errorf("the preview has %+v", m.Body.Blocks())
	}
}

// The rule of a project is for publishing. It must not hide that a draft has something that nobody can read.
func TestADraftIsAskedOnlyForWhatNobodyCanRead(t *testing.T) {
	const gone = `,{"type":"gone","value":1}`
	for _, tc := range []struct {
		items string
		to    purpose
		want  string
	}{
		{quote("forbidden"), toDraft, "<nil>"},
		{quote("forbidden"), toPublish, "Body is not valid: this word is not allowed."},
		{quote("forbidden") + gone, toDraft, "Body is not valid: block 2: the type “gone” cannot be used here."},
		{quote("") + gone, toDraft, "Body is not valid: block 2: the type “gone” cannot be used here."},
	} {
		m := struct {
			Body strictStream `json:"body"`
		}{}
		err := setFields(&m, map[string]string{"body": `{"items":[` + tc.items + `]}`}, nil, tc.to)
		if fmt.Sprint(err) != tc.want {
			t.Errorf("%s: %v, want %s", tc.items, err, tc.want)
		}
	}
}

// filmPage hides its text when it has a film.
type filmPage struct {
	page.BasePage
	HasFilm bool                       `json:"has_film"`
	Body    streamfield.Schema[quotes] `json:"body"`
}

func (filmPage) ContentType() string          { return "test.FilmPage" }
func (filmPage) TemplatePath() string         { return "" }
func (filmPage) AllowedParentTypes() []string { return nil }
func (filmPage) AllowedChildTypes() []string  { return nil }

func (p *filmPage) EditFields() []page.FieldGroup {
	if p.HasFilm {
		return []page.FieldGroup{{Fields: []string{"title", "has_film"}}}
	}
	return []page.FieldGroup{{Fields: []string{"title", "has_film", "body"}}}
}

// Publishing looks only at the form, so a field that leaves it must be finished. What only code fills is not for the
// admin to judge.
func TestAFieldThatTheFormHidesIsNoDraft(t *testing.T) {
	body := `{"items":[` + quote("") + "," + quote("Come") + `]}`
	p := &filmPage{}
	if err := bindDraft(p, map[string]string{"has_film": "", "body": body}); err != nil || len(p.Body.Blocks()) != 2 {
		t.Fatalf("a draft with an unfinished quote: %v, %v", p.Body.Blocks(), err)
	}
	if err := bindDraft(&filmPage{}, map[string]string{"has_film": "1", "body": body}); fmt.Sprint(err) != "Body is not valid: block 1 (Quote): the quote is empty." {
		t.Errorf("the form hides the quote after this, and nobody asks for it: %v", err)
	}
	dropUnfinished(p)
	if len(p.Body.Blocks()) != 1 {
		t.Errorf("the preview has %v", p.Body.Blocks())
	}
	hidden := &filmPage{HasFilm: true}
	if err := json.Unmarshal([]byte(body), &hidden.Body); err != nil {
		t.Fatal(err)
	}
	dropUnfinished(hidden)
	if len(hidden.Body.Blocks()) != 2 {
		t.Errorf("the preview has not what visitors see: %v", hidden.Body.Blocks())
	}
}
