package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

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
			"text": "First", "extra": "", "seats": "7", "price": "12.10", "sold": "1", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "doors": "18:15", "cover": "3", "maker": "1",
			"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": "<p>One & two</p>"}, map[string]any{"type": "integer", "value": 5})}, nil},
		{snippet, "name", "Full name", map[string]string{"name": "First"}, nil},
	} {
		if tc.path == page {
			tc.first["title"], tc.first["slug"] = "Concert", "concert"
		}
		saved := ask(t, env, "PUT", tc.path, tc.first)["version"]
		opened := ask(t, env, "GET", tc.path, nil)
		if opened["version"] != saved || saved == nil {
			t.Errorf("%s: saving answers version %v, opening it %v", tc.path, saved, opened["version"])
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
