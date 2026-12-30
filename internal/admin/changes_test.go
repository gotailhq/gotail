package admin

import (
	"encoding/json"
	"testing"

	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type wordingCard struct {
	Title    string
	BodyText richtext.RichText
	Colour   colour
	Wide     bool
}

func (wordingCard) Type() string { return "wording_card" }

type colour string

func (colour) Choices() []colour { return []colour{"r", "b"} }
func (c colour) String() string  { return map[colour]string{"r": "Red", "b": "Blue"}[c] }

func TestValuesInWords(t *testing.T) {
	choice := blocks.RegisterChoiceBlock("wording_colour", blocks.ChoiceOption{Value: "r", Label: "Red"}, blocks.ChoiceOption{Value: "b", Label: "Blue"})
	describe := streamfield.DescribeBlock
	for _, tc := range []struct {
		name, value string
		view        streamfield.BlockView
		want        string
	}{
		{"text", `"One"`, describe(blocks.CharBlock{}), "One"},
		{"nothing", `null`, describe(blocks.CharBlock{}), ""},
		{"a number", `12.5`, describe(blocks.FloatBlock{}), "12.5"},
		{"a ticked block", `true`, describe(blocks.BooleanBlock{}), "Yes"},
		{"an unticked block", `false`, describe(blocks.BooleanBlock{}), "No"},
		{"a ticked field", `"true"`, viewOf(FieldView{Kind: "checkbox"}), "Yes"},
		{"an empty field", `""`, viewOf(FieldView{Kind: "checkbox"}), ""},
		{"a time", `"2026-03-14T09:30"`, viewOf(FieldView{Kind: "datetime"}), "2026-03-14 09:30"},
		{"a choice", `"b"`, describe(choice), "Blue"},
		{"a choice that is gone", `"g"`, describe(choice), "g"},
		{"a select", `"2"`, viewOf(FieldView{Kind: "select", Options: []Option{{Value: "2", Label: "Two"}}}), "Two"},
		{"a struct", `{"title": "Hi", "body_text": "<p>One</p><p>Two</p>", "colour": "r", "gone": 1}`, describe(wordingCard{}), "Title: Hi\nBody Text: One\nTwo\nColour: Red"},
		{"a stream", `[{"type": "char", "value": "One"}, {"type": "gone", "value": {"a": 1}}]`,
			streamfield.BlockView{Kind: "stream", Allowed: []streamfield.BlockView{describe(blocks.CharBlock{})}}, "Short text: One\ngone: {\"a\":1}"},
		{"rich text", `"<h2>Head</h2>\n<p>One <b>bold</b>\nword, <a href=\"/news\">news</a> &amp; <a>more</a>.<br>Next</p><ul><li>a</li><li>b</li></ul><img src=\"/x.png\" alt=\"A crane\">"`,
			describe(blocks.RichTextBlock{}), "Head\nOne bold word, news (/news) & more.\nNext\n• a\n• b\n[A crane]"},
		{"a table", `"<table><tr><th>Adult</th><td>12 €</td></tr><tr><th>Child</th><td>6 €</td></tr></table>"`, describe(blocks.RichTextBlock{}), "Adult | 12 €\nChild | 6 €"},
		{"a text in a stream field", `"<p>Old text</p>"`, viewOf(FieldView{Kind: "stream"}), "<p>Old text</p>"},
		{"a text in an image field", `"Old text"`, viewOf(FieldView{Kind: "image"}), "Old text"},
		{"no image", `"0"`, viewOf(FieldView{Kind: "image"}), ""},
		{"a text in a checkbox", `"Old text"`, viewOf(FieldView{Kind: "checkbox"}), "Old text"},
		{"a stream in a text field", `{"items": []}`, viewOf(FieldView{Kind: "rich_text"}), `{"items":[]}`},
	} {
		var v any
		if err := json.Unmarshal([]byte(tc.value), &v); err != nil {
			t.Fatal(tc.name, err)
		}
		if got := (wording{}).of(tc.view, v); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
