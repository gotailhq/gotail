package tests

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

// A block was a number in the last version of the project and is a struct in this one, and nobody has filled it in again yet.
func TestABlockThatHasBecomeAStruct(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"gazette.html": `{{.Body.HTML}}`, "ship.html": `({{.Title}} {{.Crew}})`}, &gazette{})
	_, err := newSuperuser(project, "ada@test.dev", "a-long-password", "Ada", "")
	ok(t, err)
	p := &previewed{project, signIn(t, project.App, "ada@test.dev", "a-long-password")}
	const before = `{"items":[{"type":"rich_text","value":"<p>Fog.</p>"},{"type":"ship_box","value":4}]}`
	old := gazette{BasePage: page.BasePage{Title: "Harbour", PublishedAt: new(time.Now())}}
	ok(t, old.Body.Scan(before))
	ok(t, p.DB().Create(&old).Error)
	if _, body := p.visit("/harbour"); body != "<p>Fog.</p>" {
		t.Errorf("visitors see %q, and the log says that the block is left out", body)
	}

	// An editor can go on with the rest of the page, and hears what to do when it has to go online.
	p.saves(old.ID, map[string]string{"title": "The harbour", "slug": "harbour", "body": before})
	publish := fmt.Sprintf("/admin/api/pages/%d/publish", old.ID)
	if w := p.ask("POST", publish, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "block 2 (Ship box): its form has changed, and the old content doesn't fit any more. Fill it in again, or remove the block.") {
		t.Errorf("publishing it says %d %s", w.Code, w.Body)
	}
	p.saves(old.ID, map[string]string{"title": "The harbour", "slug": "harbour", "body": strings.Replace(before, "4", `{"title":"The Marie","crew":3}`, 1)})
	if w := p.ask("POST", publish, nil); w.Code != http.StatusOK {
		t.Errorf("publishing it again says %d %s", w.Code, w.Body)
	}
	if _, body := p.visit("/harbour"); body != "<p>Fog.</p>(The Marie 3)" {
		t.Errorf("visitors see %q", body)
	}
}

type verse struct {
	Text string
	By   *snippet.Ref[author]
}

func (verse) Type() string         { return "verse" }
func (verse) TemplatePath() string { return "templates/blocks/verse.html" }

// Before v0.1.6, a block had its author as {"snippet_type":"authors","snippet_id":1}. Nobody reads that any more: an editor chooses the author
// again, and until then the rest of the block is there.
func TestABlockWithAnAuthorFromBefore(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	longreadBlocks = []streamfield.Block{verse{}}
	project := newProject(t, gotail.Config{}, map[string]string{"longread.html": `{{.Body.HTML}}`, "blocks/verse.html": `{{.Text}} by {{with .By}}{{.Get.Name}}{{else}}nobody{{end}}`}, &longread{})
	_, err := newSuperuser(project, "ada@test.dev", "a-long-password", "Ada", "")
	ok(t, err)
	p := &previewed{project, signIn(t, project.App, "ada@test.dev", "a-long-password")}
	ada, old := author{Name: "Ada"}, longread{BasePage: page.BasePage{Title: "Fog", PublishedAt: new(time.Now())}}
	ok(t, p.DB().Create(&ada).Error)
	ok(t, old.Body.Append(verse{Text: "Fog", By: new(snippet.Ref[author](ada.ID))}))
	ok(t, p.DB().Create(&old).Error)
	draft := func(by string) {
		p.saves(old.ID, map[string]string{"title": "The fog", "slug": "fog", "body": `{"items":[{"type":"verse","value":{"text":"Fog","by":` + by + `}}]}`})
	}
	draft(fmt.Sprint(ada.ID))
	for table, column := range map[string]string{page.ExtrasTableName("news.Longread"): "body", "gotail_page_drafts": "data", "gotail_revisions": "data"} {
		var stored string
		hasIt := "CAST(" + column + " AS text) LIKE '%Fog%'"
		ok(t, p.DB().Table(table).Select(column).Where(hasIt).Row().Scan(&stored))
		before := regexp.MustCompile(`by(\\*)": ?(\d+)`).ReplaceAllString(stored, `by$1":{$1"snippet_id$1":$2,$1"snippet_type$1":$1"authors$1"}`) // a draft has it in a text
		if before == stored {
			t.Fatal(table, stored)
		}
		ok(t, p.DB().Exec("UPDATE "+table+" SET "+column+" = ? WHERE "+hasIt, before).Error)
	}
	p.ReloadSite()
	sees := func(want string) {
		t.Helper()
		if _, body := p.visit("/fog"); body != want {
			t.Errorf("visitors see %q, want %q", body, want)
		}
	}
	sees("Fog by nobody")

	// The form has none chosen, and nothing stands in the way of an editor.
	at := fmt.Sprintf("/admin/api/pages/%d", old.ID)
	if w := p.ask("GET", at, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `\"by\":null`) {
		t.Errorf("the form is %d %s", w.Code, w.Body)
	}
	for path, wrong := range map[string]string{fmt.Sprintf("/admin/api/snippets/authors/%d/uses", ada.ID): "fog", at + "/revisions/diff?from=published&to=current": "Body"} {
		if w := p.ask("GET", path, nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), wrong) {
			t.Errorf("%s gives %d %s", path, w.Code, w.Body)
		}
	}
	for _, by := range []string{"null", fmt.Sprint(ada.ID)} {
		draft(by)
		if w := p.ask("POST", at+"/publish", nil); w.Code != http.StatusOK {
			t.Errorf("publishing it says %d %s", w.Code, w.Body)
		}
	}
	sees("Fog by Ada")
}
