package gotail

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
)

// sectionPage has no fields of its own.
type sectionPage struct {
	page.BasePage `gorm:"embedded"`
}

func (sectionPage) ContentType() string          { return "e2e.SectionPage" }
func (sectionPage) AllowedParentTypes() []string { return nil }
func (sectionPage) AllowedChildTypes() []string  { return nil }
func (sectionPage) TemplatePath() string         { return e2eTemplatePath }

func TestSearchResultsKnowWhereAPageIsNow(t *testing.T) {
	env := newSearchEnv(t)
	env.app.pages.SetBaseURL("https://main.test")
	page.RegisterPageType(&sectionPage{})
	send := func(method, path, body string) int {
		t.Helper()
		w, out := env.do(t, method, "/admin/api/"+path, body)
		if w.Code >= 400 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		id, _ := out["id"].(float64)
		return int(id)
	}
	create := func(parent int, title, slug string) int {
		t.Helper()
		return send("POST", "pages", fmt.Sprintf(`{"parent":"%d","content_type":"e2e.SectionPage","title":%q,"slug":%q}`, parent, title, slug))
	}
	url := func(title string) string {
		t.Helper()
		hits, err := env.app.Search().Search(context.Background(), title, search.SearchOptions{})
		if err != nil || len(hits) != 1 {
			t.Fatalf("search %q: %+v, %v", title, hits, err)
		}
		return hits[0].URL
	}
	want := func(when, title, want string) {
		t.Helper()
		if got := url(title); got != want {
			t.Errorf("%s, %s is found at %q, want %q", when, title, got, want)
		}
	}

	const home = 2
	news := create(home, "Newsroom", "news")
	year := create(news, "Yearbook", "2026")
	create(year, "Harvest", "harvest")
	want("at first", "Harvest", "/news/2026/harvest")

	send("PUT", fmt.Sprintf("pages/%d", news), `{"title":"Newsroom","slug":"press"}`)
	want("after a rename above it", "Harvest", "/press/2026/harvest")

	send("POST", "pages/bulk", fmt.Sprintf(`{"action":"move","ids":[%d],"parent":%d}`, year, home))
	want("after a move", "Harvest", "/2026/harvest")

	site := send("POST", "sites", fmt.Sprintf(`{"hostname":"year.test","root_page":"%d"}`, year))
	want("on a site of its own", "Harvest", "https://year.test/harvest")
	want("next to another site", "Newsroom", "https://main.test/press")
	send("PUT", fmt.Sprintf("sites/%d", site), fmt.Sprintf(`{"hostname":"2026.test","root_page":"%d"}`, year))
	want("after a new host name", "Harvest", "https://2026.test/harvest")

	if err := env.app.SearchIndexer().Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	want("after a rebuild", "Harvest", "https://2026.test/harvest")
}
