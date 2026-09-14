package admin

import (
	"reflect"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/snippet"
)

type richTextFixture struct {
	Name    string            `json:"name"`
	Summary richtext.RichText `json:"summary"`
}

func TestDescribeFieldRichText(t *testing.T) {
	var p richTextFixture
	p.Summary = "<p>hi</p>"
	v := reflect.ValueOf(p)
	f := v.Type().Field(1)

	kind, val, allowed, table := describeField(f, v.Field(1))
	if kind != kindRichText {
		t.Errorf("kind = %v, want kindRichText", kind)
	}
	if val != "<p>hi</p>" {
		t.Errorf("value = %q, want the raw HTML string", val)
	}
	if allowed != nil || table != "" {
		t.Errorf("allowed blocks and snippet table should be empty for rich text")
	}
	if got := viewKind(kind); got != "rich_text" {
		t.Errorf("viewKind = %q, want \"rich_text\"", got)
	}
}

func TestSetFieldValueRichText(t *testing.T) {
	p := richTextFixture{}
	v := reflect.ValueOf(&p).Elem().Field(1)
	if err := setFieldValue(v, kindRichText, "<p>new</p>"); err != nil {
		t.Fatalf("setFieldValue: %v", err)
	}
	if p.Summary != richtext.RichText("<p>new</p>") {
		t.Errorf("Summary = %q, want the submitted HTML string", p.Summary)
	}
}

type refFixture struct {
	Name        string                `json:"name"`
	HeroImage   media.ImageRef        `json:"hero_image"`
	Attachment  media.DocumentRef     `json:"attachment"`
	AuthorCard  snippet.Ref[testRef]  `json:"author_card"`
}

type testRef struct{}

func (testRef) TableName() string          { return "test_refs" }
func (testRef) DisplayName() string        { return "Test Refs" }
func (testRef) ListFields() []string       { return nil }
func (testRef) SearchFields() []string     { return nil }
func (testRef) EditFields() []snippet.FieldGroup { return nil }
func (testRef) Meta() snippet.SnippetMeta  { return snippet.SnippetMeta{} }
func (testRef) Defaults() map[string]any    { return nil }

func TestDescribeFieldRefs(t *testing.T) {
	var p refFixture
	p.HeroImage = 7
	p.Attachment = 3
	p.AuthorCard = snippet.Ref[testRef](4)
	v := reflect.ValueOf(p)

	cases := []struct {
		idx   int
		kind  fieldKind
		val   string
		table string
		view  string
	}{
		{1, kindImage, "7", "", "image"},
		{2, kindDocument, "3", "", "document"},
		{3, kindSnippet, "4", "test_refs", "snippet"},
	}
	for _, c := range cases {
		f := v.Type().Field(c.idx)
		kind, val, allowed, table := describeField(f, v.Field(c.idx))
		if kind != c.kind || val != c.val || table != c.table || allowed != nil {
			t.Errorf("field %d: got (kind=%v val=%q table=%q), want (kind=%v val=%q table=%q)",
				c.idx, kind, val, table, c.kind, c.val, c.table)
		}
		if got := viewKind(kind); got != c.view {
			t.Errorf("field %d: viewKind = %q, want %q", c.idx, got, c.view)
		}
	}
}

func TestSetFieldValueRefs(t *testing.T) {
	p := refFixture{}
	e := reflect.ValueOf(&p).Elem()
	if err := setFieldValue(e.Field(1), kindImage, "7"); err != nil {
		t.Fatalf("image: %v", err)
	}
	if err := setFieldValue(e.Field(2), kindDocument, "3"); err != nil {
		t.Fatalf("document: %v", err)
	}
	if err := setFieldValue(e.Field(3), kindSnippet, "4"); err != nil {
		t.Fatalf("snippet: %v", err)
	}
	if p.HeroImage != media.ImageRef(7) || p.Attachment != media.DocumentRef(3) || p.AuthorCard != snippet.Ref[testRef](4) {
		t.Errorf("refs not set: %+v", p)
	}
	if err := setFieldValue(e.Field(1), kindImage, "not-a-number"); err == nil {
		t.Error("expected error for invalid id")
	}
}
