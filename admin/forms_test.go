package admin

import (
	"reflect"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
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
	Price      float64                      `json:"price" gotail:"min=0, max=10,step=0.01,odd"`
}

func TestModelFieldsPicksTheControl(t *testing.T) {
	doc := media.DocumentRef(3)
	fields := modelFields(reflect.ValueOf(&controlsFixture{
		Name: "Ada", Bio: "b", Summary: "<p>hi</p>", HeroImage: 7, Attachment: &doc, AuthorCard: 4, Price: 1.25,
	}))
	want := []struct {
		name, goName, kind, value string
		required                  bool
	}{
		{"name", "Name", "text", "Ada", true},
		{"Bio", "Bio", "textarea", "b", true},
		{"summary", "Summary", "rich_text", "<p>hi</p>", true},
		{"hero_image", "HeroImage", "image", "7", false},
		{"attachment", "Attachment", "document", "3", false},
		{"author_card", "AuthorCard", "snippet", "4", false},
		{"body", "Body", "stream", `{"items":[]}`, false},
		{"price", "Price", "number", "1.25", false},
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
}

func TestSetFieldsReadsReferences(t *testing.T) {
	m := controlsFixture{HeroImage: 1}
	err := setFields(reflect.ValueOf(&m), map[string]string{"hero_image": "", "attachment": "9", "author_card": "4"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.HeroImage != 0 || *m.Attachment != 9 || m.AuthorCard != 4 {
		t.Errorf("stored %+v", m)
	}
	if err := setFields(reflect.ValueOf(&m), map[string]string{"hero_image": "x"}, nil); err == nil {
		t.Error("a reference that is not an id was accepted")
	}
}
