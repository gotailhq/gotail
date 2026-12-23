package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
)

type concertPage struct {
	page.BasePage
	Text   string                           `json:"text"`
	Extra  *string                          `json:"extra"`
	Seats  *int                             `json:"seats"`
	Price  float64                          `json:"price"`
	Sold   bool                             `json:"sold"`
	Starts time.Time                        `json:"starts"`
	Day    time.Time                        `json:"day" gotail:"date"`
	Doors  *time.Time                       `json:"doors" gotail:"time"`
	Cover  media.ImageRef                   `json:"cover"`
	Maker  snippet.Ref[author]              `json:"maker"`
	Body   streamfield.Schema[posterBlocks] `json:"body"`
	Plan   *string                          `json:"plan" gorm:"type:jsonb"`
}

func (concertPage) ContentType() string          { return "test.ConcertPage" }
func (concertPage) TemplatePath() string         { return "" }
func (concertPage) AllowedParentTypes() []string { return nil }
func (concertPage) AllowedChildTypes() []string  { return nil }

func TestSomebodyElseSavedInTheMeantime(t *testing.T) {
	env := newEnv(t)
	page := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ConcertPage", "title": "Concert", "slug": "concert"})["id"])
	snippet := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	for _, tc := range []struct {
		path, field, label string
		first, second      map[string]string
	}{
		{page, "text", "Text", map[string]string{
			"text": "First", "plan": `{"rows": 4, "aisles": [1, 2]}`, "extra": "", "seats": "7", "price": "12.10", "sold": "1", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "doors": "18:15", "cover": "3", "maker": "1",
			"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": "<p>One & two</p>"}, map[string]any{"type": "integer", "value": 5})}, nil},
		{snippet, "name", "Full name", map[string]string{"name": "First"}, nil},
	} {
		if tc.path == page {
			tc.first["title"], tc.first["slug"] = "Concert", "concert"
		}
		answer := ask(t, env, "PUT", tc.path, tc.first)
		opened, saved := ask(t, env, "GET", tc.path, nil), answer["version"]
		if fmt.Sprint(answer) != fmt.Sprint(opened) || saved == nil {
			t.Errorf("%s: saving answers %v, opening it %v", tc.path, answer, opened)
		}
		if last := opened["changed"].(map[string]any); last["by"] != "Admin User" || last["own"] != true || last["at"] == "" {
			t.Errorf("%s: the last change is %v", tc.path, last)
		}
		mine := formValues(opened)
		theirs := formValues(opened)
		theirs[tc.field] = "Second"
		w, out := doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, saved), env.editor, theirs)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: a save of the version that is stored: %d %v", tc.path, w.Code, out)
		}
		newer := out["version"]

		w, out = doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, saved), env.admin, mine)
		if w.Code != http.StatusPreconditionFailed || !strings.Contains(fmt.Sprint(out["error"]), "since you opened it") {
			t.Errorf("%s: saving over it: %d %v", tc.path, w.Code, out)
		}
		now := ask(t, env, "GET", tc.path, nil)
		if fieldByName(t, now, tc.field)["value"] != "Second" || now["version"] != newer {
			t.Errorf("%s: the refused save has changed something: %v", tc.path, now)
		}
		if last := now["changed"].(map[string]any); last["by"] != "Ed Itor" || last["own"] != false {
			t.Errorf("%s: the last change is %v", tc.path, last)
		}
		if got, want := fmt.Sprint(ask(t, env, "POST", tc.path+"/changes", mine)["changes"]), fmt.Sprintf("[map[label:%s new:Second old:First status:changed]]", tc.label); got != want {
			t.Errorf("%s: what has changed: %s, want %s", tc.path, got, want)
		}
		ask(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, newer), mine)
		ask(t, env, "PUT", tc.path, theirs) // a script need not name a version
	}

	old := ask(t, env, "GET", page, nil)["version"]
	savePoster(t, env, page, map[string]string{"text": "Third"})
	if w, _ := doJSON(t, env, "POST", fmt.Sprintf("%s/publish?version=%v", page, old), env.admin, nil); w.Code != http.StatusPreconditionFailed {
		t.Errorf("publishing what nobody has seen: %d", w.Code)
	}
	if out := ask(t, env, "GET", page, nil); out["page"].(map[string]any)["live"] != false {
		t.Error("the refused page is online")
	}
	moderator := addAccount(t, env, "mod@test.dev", "moderator")
	for _, step := range []string{"publish", "unpublish", "publish"} {
		if w, out := doJSON(t, env, "POST", page+"/"+step, moderator, nil); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", step, w.Code, out)
		}
	}
	if last := ask(t, env, "GET", page, nil)["changed"].(map[string]any); last["by"] != "Admin User" {
		t.Errorf("publishing counts as a change: %v", last)
	}
	if log := fmt.Sprint(ask(t, env, "GET", "/admin/api/audit?per_page=100", nil)["rows"]); strings.Contains(log, "changes") || strings.Contains(log, "ext.") {
		t.Errorf("comparing is in the audit log: %s", log)
	}
}

func newsPage(t *testing.T, env *testEnv) string {
	t.Helper()
	return fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ReqPage", "title": "News", "slug": "news"})["id"])
}

func TestTwoSavesAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	entry := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	var reading sync.WaitGroup // until both have read the old version
	meet := func(name string) error {
		if strings.HasPrefix(name, "duet ") { // the hooks are those of all tests
			reading.Done()
			reading.Wait()
		}
		return nil
	}
	hooks.BeforeSave(func(_ context.Context, p *reqPage) error { return meet(p.Headline) })
	hooks.BeforeSave(func(_ context.Context, a *author) error { return meet(a.Name) })
	for path, field := range map[string]string{path: "headline", entry: "name"} {
		opened := ask(t, env, "GET", path, nil)
		codes := make([]int, 2)
		var saving sync.WaitGroup
		reading.Add(2)
		for i := range 2 {
			saving.Go(func() {
				vals := formValues(opened)
				vals[field] = fmt.Sprint("duet ", i)
				w, _ := doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", path, opened["version"]), env.admin, vals)
				codes[i] = w.Code
			})
		}
		saving.Wait()
		first := slices.Index(codes, http.StatusOK)
		if first < 0 || codes[1-first] != http.StatusPreconditionFailed {
			t.Errorf("%s: the saves were answered with %v", path, codes)
			continue
		}
		if stored := fieldByName(t, ask(t, env, "GET", path, nil), field)["value"]; stored != fmt.Sprint("duet ", first) {
			t.Errorf("%s: %v is stored, and %d was accepted", path, stored, first)
		}
	}
}

func TestASaveAnswersWhatAHookHasMadeOfIt(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	hooks.AfterSave(func(_ context.Context, p *reqPage) error {
		if p.Headline != "Rated by a hook" {
			return nil
		}
		return env.db.Table(page.ExtrasTableName("test.ReqPage")).Where("base_id = ?", p.ID).Update("rating", len(p.Headline)).Error
	})
	saved := ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": "Rated by a hook", "rating": "1"})
	if got := fieldByName(t, saved, "rating")["value"]; got != "15" {
		t.Errorf("the answer has the rating %v", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/publish?version=%v", path, saved["version"]), nil)
}

func TestNobodyIsBlamedForWhatCodeHasChanged(t *testing.T) {
	env := newEnv(t)
	path, entry := newsPage(t, env), fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	pages := page.NewStore(env.db)
	p, err := pages.GetDraft(t.Context(), mustID(t, strings.TrimPrefix(path, "/admin/api/pages/")))
	if err != nil {
		t.Fatal(err)
	}
	p.(*reqPage).Headline = "From an import"
	if err := pages.SavePage(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Model(&author{}).Where("name = ?", "Ines").Update("bio", "From an import").Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, entry} {
		if got := ask(t, env, "GET", path, nil)["changed"]; got != nil {
			t.Errorf("%s was changed by %v", path, got)
		}
	}
}
