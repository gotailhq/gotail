package tests

import (
	"testing"
	"time"

	"gotail.org"
	"gotail.org/core/page"
)

// A block was a number in the last version of the project and is a struct in this one, and nobody has filled it in again yet.
func TestABlockThatHasBecomeAStruct(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"gazette.html": `{{.Body.HTML}}`, "ship.html": `({{.Title}} {{.Crew}})`}, &gazette{})
	old := gazette{BasePage: page.BasePage{Title: "Harbour", PublishedAt: new(time.Now())}}
	ok(t, old.Body.Scan(`{"items":[{"type":"rich_text","value":"<p>Fog.</p>"},{"type":"ship_box","value":4}]}`))
	ok(t, p.DB().Create(&old).Error)
	if _, body := p.visit("/harbour"); body != "<p>Fog.</p>" {
		t.Errorf("visitors see %q, and the log says that the block is left out", body)
	}
}
