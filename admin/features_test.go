package admin_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

var (
	plainText = blocks.RegisterRichTextBlock("rich_text.plain", richtext.Only("bold", "link"))
	quoteCard = blocks.RegisterStructBlock("struct.quote_card", blocks.StructField{Name: "text", Block: plainText})
)

type essayBlocks struct{}

func (essayBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, plainText, quoteCard}
}

type essayPage struct {
	page.BasePage
	Story *richtext.RichText              `json:"story" gotail:"without=table|h3|h4"`
	Intro richtext.RichText               `json:"intro" gotail:"features=bold"`
	Free  richtext.RichText               `json:"free"`
	Body  streamfield.Schema[essayBlocks] `json:"body"`
}

func (essayPage) ContentType() string          { return "test.EssayPage" }
func (essayPage) TemplatePath() string         { return "" }
func (essayPage) AllowedParentTypes() []string { return nil }
func (essayPage) AllowedChildTypes() []string  { return nil }

func TestRichTextWithoutSomeFeatures(t *testing.T) {
	env := newEnv(t)
	id := ask(t, env, "POST", "/admin/api/pages", map[string]string{"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.EssayPage", "title": "Essay", "slug": "essay"})["id"]
	path := fmt.Sprint("/admin/api/pages/", id)
	opened := ask(t, env, "GET", path, nil)
	for name, want := range map[string]string{"intro": "map[only:[bold]]", "story": "map[without:[table h3 h4]]", "free": "<nil>"} {
		if got := fmt.Sprint(fieldByName(t, opened, name)["features"]); got != want {
			t.Errorf("%s offers %s, want %s", name, got, want)
		}
	}

	const table, cell = `<h3>Hours</h3><table><tbody><tr><td>9–17</td></tr></tbody></table>`, `<h2>Hours</h2><p>9–17</p>`
	stream := func(texts ...string) string {
		items := make([]map[string]any, len(texts))
		for i, text := range texts {
			kind, html, _ := strings.Cut(text, ": ")
			items[i] = map[string]any{"type": kind, "value": html}
			if kind == "struct.quote_card" {
				items[i]["value"] = map[string]any{"text": html}
			}
		}
		return streamBodyJSON(items...)
	}
	save := func(change map[string]string) map[string]string {
		t.Helper()
		vals := formValues(ask(t, env, "GET", path, nil))
		for name, value := range change {
			vals[name] = value
		}
		return formValues(ask(t, env, "PUT", path, vals))
	}
	saved := save(map[string]string{"story": table, "intro": "<p>So <i>so</i> <b>it</b></p>", "free": table,
		"body": stream("rich_text: "+table, "rich_text.plain: <h2>One</h2>", "struct.quote_card: <p><u>Two</u></p>")})
	body := stream("rich_text: "+table, "rich_text.plain: <p>One</p>", "struct.quote_card: <p>Two</p>")
	for name, want := range map[string]string{"story": cell, "intro": "<p>So so <b>it</b></p>", "free": table, "body": body} {
		if got := saved[name]; got != want && !sameJSON(got, want) {
			t.Errorf("%s is stored as %s, want %s", name, got, want)
		}
	}

	old := map[string]any{"story": table, "body": stream("rich_text.plain: " + table)}
	if err := env.db.Table(page.ExtrasTableName("test.EssayPage")).Where("base_id = ?", id).Updates(old).Error; err != nil {
		t.Fatal(err)
	}
	saved = save(map[string]string{"title": "Another", "body": stream("rich_text.plain: "+table, "rich_text.plain: "+table+"!")})
	if want := stream("rich_text.plain: "+table, "rich_text.plain: <p>Hours</p><p>9–17</p>!"); saved["story"] != table || !sameJSON(saved["body"], want) {
		t.Errorf("after another change there is %s and %s", saved["story"], saved["body"])
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}
