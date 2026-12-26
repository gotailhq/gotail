package admin_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/streamfield"
	"gotail.org/core/versioning"
)

func newPoster(t *testing.T, env *testEnv, slug string) string {
	t.Helper()
	id := ask(t, env, "POST", "/admin/api/pages", map[string]string{"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.PosterPage", "title": "Poster", "slug": slug})["id"]
	return fmt.Sprintf("/admin/api/pages/%v", id)
}

func savePoster(t *testing.T, env *testEnv, path string, values map[string]string) {
	t.Helper()
	values["title"], values["slug"] = "Poster", "poster"
	ask(t, env, "PUT", path, values)
}

func TestHistoryNamesOnlyWhatTheAccountMaySee(t *testing.T) {
	env := newEnv(t)
	if err := env.db.Create(&media.Image{Title: "Secret picture", File: "a.png"}).Error; err != nil {
		t.Fatal(err)
	}
	author := ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Secret Person"})["id"]
	path := newPoster(t, env, "poster")
	savePoster(t, env, path, map[string]string{"cover": "1", "maker": fmt.Sprint(author)})
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView)
	w, _ := doJSON(t, env, "GET", fmt.Sprintf("%s/revisions/diff?from=previous&to=%v", path, revisionsOf(t, env, path)[0]["id"]), env.editor, nil)
	if body := w.Body.String(); w.Code != http.StatusOK || strings.Contains(body, "Secret") || !strings.Contains(body, `"new":"#1"`) {
		t.Errorf("somebody who may only see pages reads %d %s", w.Code, body)
	}
}

func TestTheHistoryNamesWhatATextRefersTo(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	id := strings.TrimPrefix(path, "/admin/api/pages/")
	if err := env.db.Create(&media.Image{Title: "Crane", File: "a.png"}).Error; err != nil {
		t.Fatal(err)
	}
	text := func(html string) map[string]string {
		return map[string]string{"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": html})}
	}
	savePoster(t, env, path, text(`<p>See <a href="page:99">us</a></p>`))
	savePoster(t, env, path, text(fmt.Sprintf(`<p>See <a href="page:%s#team">us</a> <img src="image:1"></p>`, id)))
	if got := changesOf(t, env, path, "previous", revisionsOf(t, env, path)[0]["id"]); got != "Body › Rich Text changed: See us (no longer there (#99)) > See us (Poster (#"+id+")#team) [Crane (#1)]" {
		t.Errorf("the change is %q", got)
	}
}

func TestBlocksWithoutWordsAreChanges(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	one := map[string]any{"type": "rich_text", "value": "<p>One</p>"}
	savePoster(t, env, path, map[string]string{"body": streamBodyJSON(one)})
	savePoster(t, env, path, map[string]string{"body": streamBodyJSON(one, map[string]any{"type": "rich_text", "value": "<hr>"})})
	rows := revisionsOf(t, env, path)
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); got != "Body › Rich Text added:  > " {
		t.Errorf("a new line across the page is %q", got)
	}
	if got := changesOf(t, env, path, "current", rows[1]["id"]); got != "Body › Rich Text removed:  > " {
		t.Errorf("taking it away again is %q", got)
	}
}

// The program does not have a type of block any more, but the page and its old versions still have such a block.
func TestABlockWhoseTypeIsGone(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	id, err := strconv.ParseUint(strings.TrimPrefix(path, "/admin/api/pages/"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ctx, pages := t.Context(), page.NewStore(env.db)
	draft := func() *posterPage {
		t.Helper()
		p, err := pages.GetDraft(ctx, uint(id))
		if err != nil {
			t.Fatal(err)
		}
		return p.(*posterPage)
	}
	put := func() {
		t.Helper()
		p := draft()
		p.Body.Items = []streamfield.TypedBlock{{Type: "facts", Value: json.RawMessage(`{"a":1}`)}, {Type: "rich_text", Value: json.RawMessage(`"<p>One</p>"`)}}
		if err := pages.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		if items := draft().Body.Items; len(items) != 1 || items[0].Type != "rich_text" {
			t.Errorf("%s the page has %+v", when, items)
		}
	}

	put()
	shown := ask(t, env, "GET", path, nil)
	if body := fmt.Sprint(shown["fields"]); strings.Contains(body, "facts") || !strings.Contains(body, "One") {
		t.Errorf("the form has %s", body)
	}
	ask(t, env, "POST", path+"/publish", nil) // nobody could correct what nobody sees

	put()
	ask(t, env, "PUT", path, formValues(shown))
	check("after a save")

	old := map[string]any{"title": "Poster", "body": map[string]any{"items": []any{map[string]any{"type": "facts", "value": 1}, map[string]any{"type": "rich_text", "value": "<p>Two</p>"}}}}
	version, err := versioning.NewStore(env.db).CreateRevision(ctx, "test.PosterPage", uint(id), old, 1, "", "draft")
	if err != nil {
		t.Fatal(err)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%d/restore", path, version.ID), nil)
	check("after a restore")
}

func TestRestoringSaysOnlyWhatItDoes(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	savePoster(t, env, path, map[string]string{"cover": "1"})
	savePoster(t, env, path, map[string]string{"cover": "2"})
	older := revisionsOf(t, env, path)[1]["id"]
	// As saved before the project renamed a field.
	if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", `{"title": "Older", "slug": "poster", "kicker": "Gone"}`, older).Error; err != nil {
		t.Fatal(err)
	}
	if got := changesOf(t, env, path, "current", older); got != "Title changed: Poster > Older" {
		t.Errorf("restoring would change\n%s", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, older), nil)
	if got := fieldByName(t, ask(t, env, "GET", path, nil), "cover")["value"]; got != "2" {
		t.Errorf("the restore changed the cover to %v", got)
	}
}

// A project starts with a text and gives it blocks later. Its pages keep the text as their first block.
func TestAVersionFromBeforeATextWasBlocks(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	text := func(html string) map[string]string {
		return map[string]string{"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": html})}
	}
	savePoster(t, env, path, text("<p>One</p>"))
	savePoster(t, env, path, text("<p>Two</p>"))
	older := revisionsOf(t, env, path)[1]["id"]
	if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", `{"title": "Poster", "slug": "poster", "body": "<p>One</p>"}`, older).Error; err != nil {
		t.Fatal(err)
	}
	if got := changesOf(t, env, path, "current", older); got != "Body › Rich Text changed: Two > One" {
		t.Errorf("restoring would change\n%s", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, older), nil)
	if got := fieldByName(t, ask(t, env, "GET", path, nil), "body")["value"].(string); !strings.Contains(got, "One") {
		t.Errorf("the restored body is %s", got)
	}
}

// posterBody is what a project does to rename a block that is in use.
type posterBody struct {
	streamfield.Schema[posterBlocks]
}

func (b *posterBody) UnmarshalJSON(data []byte) error {
	return b.Schema.UnmarshalJSON(bytes.ReplaceAll(data, []byte(`"type":"text_with_style"`), []byte(`"type":"rich_text"`)))
}

func TestAVersionFromBeforeABlockWasRenamed(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	for _, text := range []string{"<p>One</p>", "<p>Two</p>"} {
		savePoster(t, env, path, map[string]string{"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": text})})
	}
	older := revisionsOf(t, env, path)[1]["id"]
	if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", `{"title": "Poster", "slug": "poster", "body": {"items": [{"type": "text_with_style", "value": "<p>One</p>"}]}}`, older).Error; err != nil {
		t.Fatal(err)
	}
	if got := changesOf(t, env, path, "current", older); got != "Body › Rich Text changed: Two > One" {
		t.Errorf("restoring would change\n%s", got)
	}
}

// Nobody loses its text, but a restore does not bring it back.
func TestABlockThatIsGoneIsReadableInTheHistory(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	savePoster(t, env, path, map[string]string{})
	rows := revisionsOf(t, env, path)
	if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", `{"title": "Poster", "slug": "poster", "body": {"items": [{"type": "facts", "value": {"text": "<p>Salt & rope</p>"}}]}}`, rows[1]["id"]).Error; err != nil {
		t.Fatal(err)
	}
	if got, want := changesOf(t, env, path, "previous", rows[0]["id"]), `Body › facts removed: {"text":"<p>Salt & rope</p>"} > `; !strings.Contains(got, want) {
		t.Errorf("the save has changed\n%s, and not\n%s", got, want)
	}
	if got := changesOf(t, env, path, "current", rows[1]["id"]); got != "" {
		t.Errorf("restoring would change\n%s", got)
	}
}

// The field of a version may have another type now. A restore leaves it alone, and brings back the others.
func TestAVersionFromBeforeATextWasATime(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	savePoster(t, env, path, map[string]string{"begins": "2026-03-14T19:30"})
	savePoster(t, env, path, map[string]string{"begins": "2026-03-14T20:30"})
	rows := revisionsOf(t, env, path)
	if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", `{"title": "Older", "slug": "poster", "begins": "Next Tuesday"}`, rows[1]["id"]).Error; err != nil {
		t.Fatal(err)
	}
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); !strings.Contains(got, "Begins changed: Next Tuesday > 2026-03-14 20:30:00") {
		t.Errorf("between the versions changed\n%s", got)
	}
	if got := changesOf(t, env, path, "current", rows[1]["id"]); got != "Title changed: Poster > Older" {
		t.Errorf("restoring would change\n%s", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, rows[1]["id"]), nil)
	form := ask(t, env, "GET", path, nil)
	if title, begins := fieldByName(t, form, "title")["value"], fieldByName(t, form, "begins")["value"]; title != "Older" || begins != "2026-03-14T20:30:00" {
		t.Errorf("the restored page is %v and begins %v", title, begins)
	}
}

func TestAVersionFromBeforeItsFieldsHadOtherTypes(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprintf("/admin/api/pages/%v", ask(t, env, "POST", "/admin/api/pages",
		map[string]string{"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.RecipePage", "title": "Soup", "slug": "soup"})["id"])
	ask(t, env, "PUT", path, map[string]string{"title": "Soup", "slug": "soup", "servings": "4", "is_vegan": "true", "hint": "Serve it hot"})
	created := revisionsOf(t, env, path)[1]["id"]
	for _, hint := range []string{`{"items": [{"type": "rich_text", "value": "Blocks"}]}`, `"A text that is longer than it may be now"`} {
		stored := `{"title": "Older", "slug": "soup", "servings": "a few", "is_vegan": "mostly", "hint": ` + hint + `}`
		if err := env.db.Exec("UPDATE gotail_revisions SET data = ? WHERE id = ?", stored, created).Error; err != nil {
			t.Fatal(err)
		}
		ask(t, env, "PUT", path, map[string]string{"title": "Soup", "slug": "soup"})
		if got := changesOf(t, env, path, "current", created); got != "Title changed: Soup > Older" {
			t.Errorf("restoring would change\n%s", got)
		}
		ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, created), nil)
		form := ask(t, env, "GET", path, nil)
		for name, want := range map[string]string{"title": "Older", "servings": "4", "is_vegan": "true", "hint": "Serve it hot"} {
			if got := fieldByName(t, form, name)["value"]; got != want {
				t.Errorf("the restored %s is %v, want %s", name, got, want)
			}
		}
	}
}

func TestTheHistorySaysHowMuchItKeeps(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	for max, want := range map[int]any{3: 3.0, 0: nil} {
		env.server.RevisionMax = max
		if out := ask(t, env, "GET", path+"/revisions", nil); out["limit"] != want {
			t.Errorf("with at most %d versions the history says %v", max, out["limit"])
		}
	}
}

func TestVersionsKeepLargeNumbers(t *testing.T) {
	env := newEnv(t)
	path := newPoster(t, env, "poster")
	post := func(id string) {
		t.Helper()
		savePoster(t, env, path, map[string]string{"body": `{"items": [{"type": "integer", "value": ` + id + `}]}`})
	}
	post("1234567890123456789")
	post("1234567890123456788")
	rows := revisionsOf(t, env, path)
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); got != "Body › Integer changed: 1234567890123456789 > 1234567890123456788" {
		t.Errorf("the change is %q", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, rows[1]["id"]), nil)
	if got := fieldByName(t, ask(t, env, "GET", path, nil), "body")["value"].(string); !strings.Contains(got, "1234567890123456789") {
		t.Errorf("the restored block is %s", got)
	}
}
