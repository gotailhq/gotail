package page

import (
	"fmt"
	"strings"
	"testing"
)

// panelPage is a page type whose panels are set per test, so the validation can
// be exercised without one type per case.
type panelPage struct {
	BasePage
	Headline string  `json:"headline"`
	Body     string  `json:"body"`
	Deck     *string `json:"deck"`
}

func (panelPage) ContentType() string          { return "panels.PanelPage" }
func (panelPage) TemplatePath() string         { return "" }
func (panelPage) AllowedParentTypes() []string { return nil }
func (panelPage) AllowedChildTypes() []string  { return nil }

var panelDeclaration struct {
	content []FieldGroup
	promote []FieldGroup
}

func (panelPage) EditFields() []FieldGroup    { return panelDeclaration.content }
func (panelPage) PromoteFields() []FieldGroup { return panelDeclaration.promote }

// check validates one declaration the way registration does, with the panics
// turned into a message the test can look at.
func check(t *testing.T, content, promote []FieldGroup) (message string) {
	t.Helper()
	panelDeclaration.content, panelDeclaration.promote = content, promote
	defer func() {
		if r := recover(); r != nil {
			message = fmt.Sprint(r)
		}
	}()
	checkPanels(&panelPage{})
	return ""
}

func TestPanelValidation(t *testing.T) {
	cases := []struct {
		name    string
		content []FieldGroup
		promote []FieldGroup
		want    string // substring of the panic; empty means accepted
	}{
		{
			name:    "content panels in order",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "Headline", "Body"}}},
		},
		{
			name:    "the title on top of the tab, under no heading",
			content: []FieldGroup{{Fields: []string{"title"}}, {Title: "Story", Fields: []string{"Headline", "Body"}}},
		},
		{
			name:    "framework fields may be placed",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "headline", "body"}}},
		},
		{
			name:    "promote may hold a field of the type",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "headline", "deck"}}},
			promote: []FieldGroup{{Title: "Sharing", Fields: []string{"slug", "body"}}},
		},
		{
			name:    "a field the form would never offer",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "headlin"}}},
			want:    "unknown field",
		},
		{
			name:    "the same field in both tabs",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "headline"}}},
			promote: []FieldGroup{{Title: "Sharing", Fields: []string{"Headline"}}},
			want:    "twice",
		},
		{
			name:    "a required field hidden by the declaration",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "Deck"}}},
			want:    "hides required field",
		},
		{
			name:    "the title left to the framework",
			content: []FieldGroup{{Title: "Story", Fields: []string{"Headline", "Body"}}},
			want:    "does not place the title",
		},
		{
			name:    "the title moved to the other tab",
			content: []FieldGroup{{Title: "Story", Fields: []string{"headline", "body", "deck"}}},
			promote: []FieldGroup{{Title: "Title", Fields: []string{"title", "slug"}}},
		},
		{
			name:    "a required field offered by the other tab",
			content: []FieldGroup{{Title: "Story", Fields: []string{"title", "headline", "deck"}}},
			promote: []FieldGroup{{Title: "More", Fields: []string{"body", "slug"}}},
		},
		{
			name:    "hiding the SEO fields is a choice, not an error",
			promote: []FieldGroup{{Title: "URL", Fields: []string{"slug", "meta_title"}}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := check(t, c.content, c.promote)
			switch {
			case c.want == "" && got != "":
				t.Errorf("declaration refused: %s", got)
			case c.want != "" && !strings.Contains(got, c.want):
				t.Errorf("message = %q, want it to mention %q", got, c.want)
			}
		})
	}
}

// TestFieldNameResolution: a panel may name a field the way it is written in Go
// or the way the form keys it, and both answer the same canonical name.
func TestFieldNameResolution(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Body", "body"},
		{"body", "body"},
		{"Headline", "headline"},
		{"title", "title"},
		{"Title", "title"},
		{"MetaTitle", "meta_title"},
		{"noexist", ""},
	} {
		got, ok := FieldName(&panelPage{}, c.in)
		if c.want == "" {
			if ok {
				t.Errorf("FieldName(%q) = %q, want no field", c.in, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("FieldName(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
}
