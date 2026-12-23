package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

type posterBlocks struct{}

func (posterBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.BlockQuoteBlock{}, blocks.ImageChooserBlock{}, blocks.PageChooserBlock{}, blocks.IntegerBlock{}}
}

type posterPage struct {
	page.BasePage
	Cover media.ImageRef                   `json:"cover"`
	Maker snippet.Ref[author]              `json:"maker" label:"Made by"`
	Body  streamfield.Schema[posterBlocks] `json:"body"`
}

func (posterPage) ContentType() string          { return "test.PosterPage" }
func (posterPage) TemplatePath() string         { return "" }
func (posterPage) AllowedParentTypes() []string { return nil }
func (posterPage) AllowedChildTypes() []string  { return nil }

// streamBodyJSON builds the wire value of a stream field.
func streamBodyJSON(items ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}

// ask sends a request and fails the test when it is refused.
func ask(t *testing.T, env *testEnv, method, path string, body any) map[string]any {
	t.Helper()
	w, out := doJSON(t, env, method, path, env.admin, body)
	if w.Code >= 300 {
		t.Fatalf("%s %s: %d %v", method, path, w.Code, out)
	}
	return out
}

// revisionsOf lists a history, newest first.
func revisionsOf(t *testing.T, env *testEnv, path string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	for _, r := range ask(t, env, "GET", path+"/revisions", nil)["rows"].([]any) {
		rows = append(rows, r.(map[string]any))
	}
	return rows
}

func statuses(rows []map[string]any) string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%v (%v)", r["comment"], r["status"]))
	}
	return strings.Join(out, ", ")
}

// changesOf writes every change between two versions on a line.
func changesOf(t *testing.T, env *testEnv, path string, from, to any) string {
	t.Helper()
	var out []string
	for _, c := range ask(t, env, "GET", fmt.Sprintf("%s/revisions/diff?from=%v&to=%v", path, from, to), nil)["changes"].([]any) {
		c := c.(map[string]any)
		out = append(out, fmt.Sprintf("%v %v: %v > %v", c["label"], c["status"], c["old"], c["new"]))
	}
	return strings.ReplaceAll(strings.Join(out, "\n"), "<nil>", "")
}

func TestHistoryOfAPage(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	crane := ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines Crane"})["id"]
	for _, title := range []string{"Harbour", "Lighthouse"} {
		if err := env.db.Create(&media.Image{Title: title, File: title + ".png"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	id := ask(t, env, "POST", "/admin/api/pages", map[string]string{"parent": fmt.Sprint(home), "content_type": "test.PosterPage", "title": "Poster", "slug": "poster"})["id"]
	path := fmt.Sprintf("/admin/api/pages/%v", id)
	text := func(html string) map[string]any { return map[string]any{"type": "rich_text", "value": html} }
	quote := map[string]any{"type": "block_quote", "value": map[string]any{"content": "A quote", "citation": "Someone"}}
	save := func(title string, values map[string]string) {
		t.Helper()
		values["title"], values["slug"] = title, "poster"
		ask(t, env, "PUT", path, values)
	}
	save("Poster", map[string]string{"cover": "1", "maker": "", "body": streamBodyJSON(text("<p>The first ferry of the day</p>"), quote)})
	save("The poster", map[string]string{"cover": "2", "maker": fmt.Sprint(crane), "body": streamBodyJSON(
		text("<p>The last ferry of the day</p>"), map[string]any{"type": "page_chooser", "value": home}, map[string]any{"type": "image_chooser", "value": 99})})

	rows := revisionsOf(t, env, path)
	if got, want := statuses(rows), "Draft saved (draft), Draft saved (draft), Created (draft)"; got != want {
		t.Fatalf("history: %s, want %s", got, want)
	}
	if rows[0]["created_by"] != "Admin User" || rows[0]["created_at"] == "" {
		t.Errorf("the newest version: %v", rows[0])
	}
	newest, older := rows[0]["id"], rows[1]["id"]
	const want = `Title changed: Poster > The poster
Cover changed: Harbour (#1) > Lighthouse (#2)
Made by changed:  > Ines Crane (#1)
Body › Rich Text changed: The first ferry of the day > The last ferry of the day
Body › Block Quote removed: Content: A quote
Citation: Someone > 
Body › Page Chooser added:  > Home (#2)
Body › Image Chooser added:  > no longer there (#99)`
	if got := changesOf(t, env, path, "previous", newest); got != want {
		t.Errorf("the last save changed\n%s\nwant\n%s", got, want)
	}
	if got := changesOf(t, env, path, older, newest); got != want {
		t.Errorf("between the two last versions:\n%s", got)
	}
	if got := changesOf(t, env, path, "current", older); !strings.HasPrefix(got, "Title changed: The poster > Poster\n") {
		t.Errorf("restoring would change\n%s", got)
	}
	if got := changesOf(t, env, path, "current", newest); got != "" {
		t.Errorf("the page differs from its newest version:\n%s", got)
	}
	if w, _ := doJSON(t, env, "GET", fmt.Sprintf("%s/revisions/diff?from=previous&to=%v", path, rows[2]["id"]), env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("something came before the first version: %d", w.Code)
	}

	if got := changesOf(t, env, path, "published", "current"); !strings.Contains(got, "Title added:  > The poster") {
		t.Errorf("publishing would bring\n%s", got)
	}
	ask(t, env, "POST", path+"/publish", nil)
	if got := changesOf(t, env, path, "published", "current"); got != "" {
		t.Errorf("after publishing the draft still differs:\n%s", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, older), nil)
	if got := changesOf(t, env, path, "published", "current"); !strings.HasPrefix(got, "Title changed: The poster > Poster\n") {
		t.Errorf("publishing the restored version would change\n%s", got)
	}
	if out := ask(t, env, "GET", path+"/revisions", nil); out["published_id"] != newest {
		t.Errorf("version %v is online, want %v", out["published_id"], newest)
	}
	if out := ask(t, env, "GET", path, nil); out["page"].(map[string]any)["has_unpublished_changes"] != true || !strings.Contains(fmt.Sprint(fieldByName(t, out, "body")["value"]), "A quote") {
		t.Errorf("the restored version is not the draft: %v", out)
	}
	ask(t, env, "POST", path+"/publish", nil)
	save("The poster", map[string]string{})
	ask(t, env, "POST", path+"/unpublish", nil)
	if got, want := statuses(revisionsOf(t, env, path)), fmt.Sprintf("Unpublished (unpublished), Draft saved (published + draft), Restored version #%v (published), Draft saved (published), Draft saved (draft), Created (draft)", older); got != want {
		t.Errorf("history:\n%s, want\n%s", got, want)
	}

	out := ask(t, env, "GET", path+"/revisions?page=2&per_page=4", nil)
	if out["total"] != 6.0 || len(out["rows"].([]any)) != 2 || out["title"] != "The poster" || out["published_id"] != nil {
		t.Errorf("the second page of the history: %v", out)
	}
	if got := fmt.Sprint(out["crumbs"]); !strings.HasSuffix(got, fmt.Sprintf("map[label:The poster url:/pages/%v]]", id)) {
		t.Errorf("breadcrumbs: %s", got)
	}

	other := createPage(t, env, home, "Other", "other")
	foreign := revisionsOf(t, env, fmt.Sprintf("/admin/api/pages/%d", other))[0]["id"]
	for _, request := range []string{
		fmt.Sprintf("GET /revisions/diff?from=previous&to=%v", foreign),
		fmt.Sprintf("GET /revisions/diff?from=%v&to=%v", foreign, newest),
		"GET /revisions/diff?to=" + fmt.Sprint(newest),
		"GET /revisions/diff?from=previous&to=current",
		fmt.Sprintf("POST /revisions/%v/restore", foreign),
	} {
		method, rest, _ := strings.Cut(request, " ")
		if w, out := doJSON(t, env, method, path+rest, env.admin, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %v, want 404", request, w.Code, out)
		}
	}
	if w, _ := doJSON(t, env, "GET", path+"/revisions", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
}

func TestHistoryOfASnippet(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprintf("/admin/api/snippets/test_authors/%v", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Jane", "bio": "Writer"})["id"])
	for range 2 { // an identical save records nothing
		ask(t, env, "PUT", path, map[string]string{"name": "Janet", "bio": "Writer"})
	}
	rows := revisionsOf(t, env, path)
	if len(rows) != 2 || rows[0]["created_by"] != "Admin User" || rows[0]["status"] != "published" {
		t.Fatalf("history: %v", rows)
	}
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); got != "Full name changed: Jane > Janet" {
		t.Errorf("the save changed %s", got)
	}
	out := ask(t, env, "GET", path+"/revisions", nil)
	if got, want := fmt.Sprint(out["crumbs"]), "[map[label:Snippets url:/snippets] map[label:Authors url:/snippets/test_authors] map[label:Janet url:/snippets/test_authors/1]]"; got != want {
		t.Errorf("breadcrumbs: %s, want %s", got, want)
	}

	viewer, restore := viewerCookie(t, env), fmt.Sprintf("%s/revisions/%v/restore", path, rows[1]["id"])
	if w, _ := doJSON(t, env, "GET", path+"/revisions", viewer, nil); w.Code != http.StatusOK {
		t.Errorf("a viewer reads the history: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", restore, viewer, nil); w.Code != http.StatusForbidden {
		t.Errorf("a viewer restores: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", restore, env.editor, nil); w.Code != http.StatusOK {
		t.Fatalf("an editor restores: %d", w.Code)
	}
	if got := fieldByName(t, ask(t, env, "GET", path, nil), "name")["value"]; got != "Jane" {
		t.Errorf("after the restore the name is %v", got)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/snippets/nope/1/revisions", env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("an unknown type: %d", w.Code)
	}
}
