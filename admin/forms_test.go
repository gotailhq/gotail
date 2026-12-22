package admin

import (
	"reflect"
	"testing"
	"time"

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
	if err := setFieldValue(v, kindRichText, "<p>new</p>", nil, nil); err != nil {
		t.Fatalf("setFieldValue: %v", err)
	}
	if p.Summary != richtext.RichText("<p>new</p>") {
		t.Errorf("Summary = %q, want the submitted HTML string", p.Summary)
	}
}

type refFixture struct {
	Name       string               `json:"name"`
	HeroImage  media.ImageRef       `json:"hero_image"`
	Attachment media.DocumentRef    `json:"attachment"`
	AuthorCard snippet.Ref[testRef] `json:"author_card"`
}

type testRef struct{}

func (testRef) TableName() string                { return "test_refs" }
func (testRef) DisplayName() string              { return "Test Refs" }
func (testRef) ListFields() []string             { return nil }
func (testRef) SearchFields() []string           { return nil }
func (testRef) EditFields() []snippet.FieldGroup { return nil }
func (testRef) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (testRef) Defaults() map[string]any         { return nil }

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
	if err := setFieldValue(e.Field(1), kindImage, "7", nil, nil); err != nil {
		t.Fatalf("image: %v", err)
	}
	if err := setFieldValue(e.Field(2), kindDocument, "3", nil, nil); err != nil {
		t.Fatalf("document: %v", err)
	}
	if err := setFieldValue(e.Field(3), kindSnippet, "4", nil, nil); err != nil {
		t.Fatalf("snippet: %v", err)
	}
	if p.HeroImage != media.ImageRef(7) || p.Attachment != media.DocumentRef(3) || p.AuthorCard != snippet.Ref[testRef](4) {
		t.Errorf("refs not set: %+v", p)
	}
	if err := setFieldValue(e.Field(1), kindImage, "not-a-number", nil, nil); err == nil {
		t.Error("expected error for invalid id")
	}
}

type timeFixture struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	Day  time.Time `json:"day" gotail:"date"`
	Hour time.Time `json:"hour" gotail:"time"`
}

func TestDescribeFieldTimeModes(t *testing.T) {
	var p timeFixture
	full := time.Date(2026, 1, 15, 14, 30, 5, 0, time.UTC)
	p.At = full
	p.Day = full
	p.Hour = time.Date(1, 1, 1, 14, 30, 0, 0, time.UTC)
	v := reflect.ValueOf(p)

	cases := []struct {
		idx  int
		val  string
		mode string
	}{
		{1, "2026-01-15T14:30:05", "datetime"}, // no tag: datetime default
		{2, "2026-01-15", "date"},
		{3, "14:30", "time"},
	}
	for _, c := range cases {
		f := v.Type().Field(c.idx)
		kind, val, allowed, table := describeField(f, v.Field(c.idx))
		if kind != kindTime || val != c.val || allowed != nil || table != "" {
			t.Errorf("field %d: got (kind=%v val=%q), want (kindTime %q)", c.idx, kind, val, c.val)
		}
		if got := dateMode(f); got != c.mode {
			t.Errorf("field %d: dateMode = %q, want %q", c.idx, got, c.mode)
		}
	}
}

func TestSetFieldValueTimeModes(t *testing.T) {
	p := timeFixture{}
	e := reflect.ValueOf(&p).Elem()
	if err := setFieldValue(e.Field(1), kindTime, "2026-01-15T14:30", nil, nil); err != nil {
		t.Fatalf("datetime: %v", err)
	}
	if err := setFieldValue(e.Field(2), kindTime, "2026-01-15", nil, nil); err != nil {
		t.Fatalf("date: %v", err)
	}
	if err := setFieldValue(e.Field(3), kindTime, "14:30", nil, nil); err != nil {
		t.Fatalf("time: %v", err)
	}
	if p.At != time.Date(2026, 1, 15, 14, 30, 0, 0, time.UTC) {
		t.Errorf("At = %v, want 2026-01-15T14:30 UTC", p.At)
	}
	if p.Day != time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC) {
		t.Errorf("Day = %v, want midnight 2026-01-15 UTC", p.Day)
	}
	if p.Hour != time.Date(1, 1, 1, 14, 30, 0, 0, time.UTC) {
		t.Errorf("Hour = %v, want the year-1 sentinel at 14:30 UTC", p.Hour)
	}
	if err := setFieldValue(e.Field(1), kindTime, "bogus", nil, nil); err == nil {
		t.Error("expected error for invalid time")
	}
}

type numberFixture struct {
	Name  string  `json:"name"`
	Count int     `json:"count" gotail:"min=2,max=10"`
	Price float64 `json:"price" gotail:"step=0.01"`
	Bare  int     `json:"bare"`
}

func TestNumberParams(t *testing.T) {
	var p numberFixture
	v := reflect.ValueOf(p)

	min, max, step := numberParams(v.Type().Field(1))
	if min == nil || *min != 2 || max == nil || *max != 10 || step != nil {
		t.Errorf("count params = (%v %v %v), want (2 10 nil)", min, max, step)
	}
	min, max, step = numberParams(v.Type().Field(2))
	if min != nil || max != nil || step == nil || *step != 0.01 {
		t.Errorf("price params = (%v %v %v), want (nil nil 0.01)", min, max, step)
	}
	min, max, step = numberParams(v.Type().Field(3))
	if min != nil || max != nil || step != nil {
		t.Errorf("bare params = (%v %v %v), want all nil", min, max, step)
	}

	// The view model carries the declared constraints through to the SPA.
	specs := objectFields(v)
	if specs[1].MinValue == nil || *specs[1].MinValue != 2 || specs[1].MaxValue == nil || *specs[1].MaxValue != 10 {
		t.Errorf("count spec min/max = (%v %v), want (2 10)", specs[1].MinValue, specs[1].MaxValue)
	}
	if specs[2].Step == nil || *specs[2].Step != 0.01 {
		t.Errorf("price spec step = %v, want 0.01", specs[2].Step)
	}
}

func TestSetFieldValueNumberBounds(t *testing.T) {
	p := numberFixture{}
	e := reflect.ValueOf(&p).Elem()
	min, max, _ := numberParams(e.Type().Field(1))

	if err := setFieldValue(e.Field(1), kindNumber, "5", min, max); err != nil {
		t.Fatalf("in-range: %v", err)
	}
	if p.Count != 5 {
		t.Errorf("Count = %d, want 5", p.Count)
	}
	if err := setFieldValue(e.Field(1), kindNumber, "1", min, max); err == nil {
		t.Error("expected error for value below minimum")
	}
	if err := setFieldValue(e.Field(1), kindNumber, "11", min, max); err == nil {
		t.Error("expected error for value above maximum")
	}

	pmin, pmax, _ := numberParams(e.Type().Field(2))
	if err := setFieldValue(e.Field(2), kindFloat, "0.5", pmin, pmax); err != nil {
		t.Fatalf("float in-range: %v", err)
	}
	if p.Price != 0.5 {
		t.Errorf("Price = %v, want 0.5", p.Price)
	}
	if err := setFieldValue(e.Field(2), kindFloat, "abc", pmin, pmax); err == nil {
		t.Error("expected error for invalid float")
	}
}
