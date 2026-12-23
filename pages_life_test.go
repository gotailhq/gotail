package gotail

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/page"
)

type retiredPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (retiredPage) ContentType() string          { return "e2e.RetiredPage" }
func (retiredPage) AllowedParentTypes() []string { return nil }
func (retiredPage) AllowedChildTypes() []string  { return nil }
func (retiredPage) TemplatePath() string         { return e2eTemplatePath }

func visit(app *App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func (e *searchEnv) must(t *testing.T, method, path, body string) map[string]any {
	t.Helper()
	w, out := e.do(t, method, "/admin/api/"+path, body)
	if w.Code >= 400 {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return out
}

func TestPagesOfATypeThatIsGone(t *testing.T) {
	env := newSearchEnv(t, &retiredPage{})
	for _, slug := range []string{"news", "more"} {
		id := env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.RetiredPage","title":"News","slug":"`+slug+`"}`)["id"]
		env.must(t, "PUT", fmt.Sprint("pages/", id), `{"title":"News","slug":"`+slug+`","body":"x"}`)
		env.must(t, "POST", fmt.Sprintf("pages/%v/publish", id), "")
	}
	page.ResetPageTypes()
	page.RegisterPageType(&page.RootPage{})
	page.RegisterPageType(&e2ePage{})
	if w := visit(env.app, "/news"); w.Code != http.StatusNotFound {
		t.Errorf("a visitor gets %d, want 404", w.Code)
	}
	env.must(t, "GET", "pages/3", "")
	if w, out := env.do(t, "POST", "/admin/api/pages/3/publish", ""); w.Code != 400 || out["error"] == nil {
		t.Errorf("publishing it: %d %v", w.Code, out)
	}
	if w, out := env.do(t, "PUT", "/admin/api/pages/3", `{"title":"News","slug":"news"}`); w.Code != 400 || out["error"] == nil {
		t.Errorf("saving it: %d %v", w.Code, out)
	}
	version := env.must(t, "GET", "pages/3/revisions", "")["rows"].([]any)[0].(map[string]any)["id"]
	env.must(t, "GET", "pages/3/revisions/diff?from=published&to=current", "")
	env.must(t, "GET", fmt.Sprintf("pages/3/revisions/diff?from=current&to=%v", version), "")
	if w, out := env.do(t, "POST", fmt.Sprintf("/admin/api/pages/3/revisions/%v/restore", version), ""); w.Code != 400 || out["error"] == nil {
		t.Errorf("restoring it: %d %v", w.Code, out)
	}
	env.must(t, "POST", "pages/4/unpublish", "")
	if out := env.must(t, "POST", "pages/bulk", `{"action":"move","ids":[4],"parent":3}`); fmt.Sprint(out["results"].([]any)[0].(map[string]any)["ok"]) != "true" {
		t.Errorf("moving it: %v", out)
	}
	env.must(t, "DELETE", "pages/3", "")
}

func TestADraftDoesNotTouchTheSitemap(t *testing.T) {
	env := newSearchEnv(t)
	lastmod := func() string {
		return regexp.MustCompile(`<lastmod>.*?</lastmod>`).FindString(visit(env.app, "/sitemap.xml").Body.String())
	}
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"First"}`)
	env.must(t, "POST", "pages/2/publish", "")
	before := lastmod()
	time.Sleep(1100 * time.Millisecond)
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"Only a draft"}`)
	if after := lastmod(); before == "" || after != before {
		t.Errorf("a draft moved the date in the sitemap from %s to %s", before, after)
	}
}

func TestTheHistoryKeepsAnUnpublishing(t *testing.T) {
	env := newSearchEnv(t)
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"First"}`)
	for _, step := range []string{"publish", "unpublish", "publish"} {
		env.must(t, "POST", "pages/2/"+step, "")
	}
	var history []string
	for _, r := range env.must(t, "GET", "pages/2/revisions", "")["rows"].([]any) {
		history = append(history, fmt.Sprint(r.(map[string]any)["status"]))
	}
	if !slices.Equal(history, []string{"published", "unpublished", "published"}) {
		t.Errorf("the history says %v", history)
	}
}

func TestTheSiteComesBackWithItsDatabase(t *testing.T) {
	env := newSearchEnv(t)
	away := false
	err := env.app.db.Callback().Query().Before("gorm:query").Register("away", func(tx *gorm.DB) {
		if away {
			_ = tx.AddError(errors.New("connection refused"))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	env.app.ReloadSite()
	away = true
	if w := visit(env.app, "/"); w.Code != 500 {
		t.Errorf("without the database a visitor gets %d, want 500", w.Code)
	}
	away = false
	if w := visit(env.app, "/"); w.Code != 200 {
		t.Errorf("with the database back a visitor gets %d", w.Code)
	}
}
