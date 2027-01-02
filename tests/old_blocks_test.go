package tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gotail.org"
	"gotail.org/core/page"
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
