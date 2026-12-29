package versioning_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
)

// written is a difference on one line, such as "body/char changed one > two".
func written(old, new map[string]any) string {
	var out []string
	for _, d := range versioning.Diff(old, new) {
		text := d.Field
		if d.Block != "" {
			text += "/" + d.Block
		}
		text += " " + d.Status
		if d.Old != nil {
			text += " " + fmt.Sprint(d.Old)
		}
		if d.New != nil {
			text += " > " + fmt.Sprint(d.New)
		}
		out = append(out, text)
	}
	return strings.Join(out, ", ")
}

func TestDiffFields(t *testing.T) {
	old := map[string]any{"title": "A", "slug": "a", "seo": map[string]any{"noindex": true}}
	new := map[string]any{"title": "B", "slug": "a", "author": "Jane"}
	if got, want := written(old, new), "author added > Jane, seo removed map[noindex:true], title changed A > B"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestDiffBlocks(t *testing.T) {
	// "char:one" is a block of the type char with the value one.
	body := func(list string) map[string]any {
		items := []any{}
		for _, b := range strings.Split(list, "|") {
			if typ, value, ok := strings.Cut(b, ":"); ok {
				items = append(items, map[string]any{"type": typ, "value": value})
			}
		}
		return map[string]any{"body": map[string]any{"items": items}}
	}
	for _, tc := range []struct{ name, old, new, want string }{
		{"the same", "char:one", "char:one", ""},
		{"one of two equal blocks goes", "char:same|char:same", "char:same", "body/char removed same"},
		{"equal blocks are added", "char:same", "char:same|char:same", "body/char added > same"},
		{"the first of two equal blocks goes", "image:0|char:a|image:0", "char:a|image:0", "body/image removed 0"},
		{"another one comes to the beginning", "char:a|image:0", "image:0|char:a|image:0", "body/image added > 0"},
		{"the first of two equal neighbours changes", "char:the old ferry|char:the old ferry", "char:the new ferry|char:the old ferry", "body/char changed the old ferry > the new ferry"},
		{"another order", "char:a|char:b|char:a", "char:a|char:a|char:b", "body reordered"},
		{"a word changes", "char:the old ferry|char:end", "char:the new ferry|char:end", "body/char changed the old ferry > the new ferry"},
		{"the first goes and the second changes", "char:gone for good|char:the old ferry", "char:the new ferry", "body/char removed gone for good, body/char changed the old ferry > the new ferry"},
		{"a change in a moved block", "char:the old ferry|char:end", "char:end|char:the new ferry", "body/char changed the old ferry > the new ferry, body reordered"},
		{"nothing alike in the same place", "char:start|image:3", "char:intro words|char:start|image:4", "body/char added > intro words, body/image changed 3 > 4"},
		{"another type", "char:one", "text:one", "body/char removed one, body/text added > one"},
		{"nothing alike elsewhere", "char:a|char:b|char:a", "char:b|char:c", "body/char removed a, body/char changed a > c"},
	} {
		if got := written(body(tc.old), body(tc.new)); got != tc.want {
			t.Errorf("%s: got  %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

func TestDiffOfVeryManyBlocks(t *testing.T) {
	stream := func(n int) map[string]any {
		items := make([]any, 5000)
		for i := range items {
			items[i] = map[string]any{"type": "char", "value": fmt.Sprintf("text %d", i*n)}
		}
		return map[string]any{"body": map[string]any{"items": items}}
	}
	if got := len(versioning.Diff(stream(1), stream(7))); got < 4000 {
		t.Errorf("%d differences", got)
	}
}

func TestDiffIgnoresThePayloadShape(t *testing.T) {
	streamfield.ResetBlocks()
	blocks.RegisterAll()
	defer streamfield.ResetBlocks()
	body := func(value string) (content map[string]any) {
		if err := json.Unmarshal([]byte(`{"body": {"items": [{"type": "char", "value": `+value+`}]}}`), &content); err != nil {
			t.Fatal(err)
		}
		return content
	}
	if got := written(body(`{"value": "one"}`), body(`"one"`)); got != "" {
		t.Errorf("the shape alone is a change: %s", got)
	}
	if got := written(body(`{"value": "one"}`), body(`"one or two"`)); got != "body/char changed one > one or two" {
		t.Errorf("got %s", got)
	}
}
