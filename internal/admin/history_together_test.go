package admin_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/versioning"
)

// cutting has a database that goes away as soon as something is written to the history, if isCut is set. A program
// that ends at that moment leaves the same behind.
type cutting struct {
	*testEnv
	isCut bool
}

func newCutting(t *testing.T) *cutting {
	t.Helper()
	env := &cutting{testEnv: newEnv(t)}
	env.server.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	cut := func(db *gorm.DB) {
		if env.isCut && db.Statement.Table == (versioning.Revision{}).TableName() {
			_ = db.AddError(errors.New("the connection is gone"))
		}
	}
	err := errors.Join(env.db.Callback().Create().Before("gorm:create").Register("test:cut", cut),
		env.db.Callback().Update().Before("gorm:update").Register("test:cut", cut))
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// whole does something without the database, which has to leave everything as it was, and then with it.
func (env *cutting) whole(t *testing.T, name string, state func() string, do func() (code int)) {
	t.Helper()
	before := state()
	env.isCut = true
	code := do()
	env.isCut = false
	if after := state(); code < 500 || after != before {
		t.Errorf("%s: the answer is %d, and from\n%s\nhas become\n%s", name, code, before, after)
	}
	if code := do(); code >= 300 {
		t.Errorf("%s, with the database: %d", name, code)
	}
}

func TestAPageIsStoredTogetherWithItsHistory(t *testing.T) {
	env := newCutting(t)
	home, moderator := homePageID(t, env.testEnv), addAccount(t, env.testEnv, "mod@test.dev", rbac.RoleModerator)
	send := func(session, method, path string, body any) int {
		w, _ := doJSON(t, env.testEnv, method, "/admin/api/"+path, session, body)
		return w.Code
	}
	pages := func() string { return fmt.Sprint(pageIDs(t, env.testEnv, home)) }
	env.whole(t, "creating it", pages, func() int {
		return send(env.admin, "POST", "pages", map[string]string{"parent": fmt.Sprint(home), "content_type": "test.ReqPage", "title": "News", "slug": "news"})
	})
	id := pageIDs(t, env.testEnv, home)[0]
	path := fmt.Sprint("pages/", id)
	state := func() string { // the page for its editors and for visitors, and its history
		form, history := ask(t, env.testEnv, "GET", "/admin/api/"+path, nil), ask(t, env.testEnv, "GET", "/admin/api/"+path+"/revisions", nil)
		row, headline := form["page"].(map[string]any), fieldByName(t, form, "headline")["value"]
		return fmt.Sprint(headline, " live ", row["live"], ", a draft ", row["has_unpublished_changes"], ", online is version ", history["published_id"], " of ", history["rows"])
	}
	save := func(headline string) func() int {
		return func() int {
			return send(env.admin, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": headline})
		}
	}
	post := func(action string) func() int {
		return func() int { return send(env.admin, "POST", path+"/"+action, nil) }
	}
	inList := func(action string) func() int {
		return func() int {
			if _, results, _ := bulk(t, env.testEnv, env.admin, action, []uint{id}, nil); !results[0].OK {
				return http.StatusInternalServerError
			}
			return http.StatusOK
		}
	}
	for _, step := range []struct {
		name string
		do   func() int
		want string // the newest entry of the history
	}{
		{"saving it", save("One"), "Draft saved (draft)"},
		{"publishing it", post("publish"), "Draft saved (published)"},
		{"saving a draft", save("Two"), "Draft saved (published + draft)"},
		{"discarding the draft", post("discard"), "Draft discarded (published)"},
		{"saving another draft", save("Three"), "Draft saved (published + draft)"},
		{"publishing it in the list", inList("publish"), "Draft saved (published)"},
		{"taking it offline", post("unpublish"), "Unpublished (unpublished)"},
		{"publishing the same once more", post("publish"), "Published (published)"},
		{"taking it offline in the list", inList("unpublish"), "Unpublished (unpublished)"},
		{"restoring a version", func() int {
			rows := revisionsOf(t, env.testEnv, "/admin/api/"+path)
			return post(fmt.Sprintf("revisions/%v/restore", rows[3]["id"]))()
		}, "Restored version"},
		{"approving it", func() int {
			_ = send(env.admin, "POST", path+"/submit", map[string]string{}) // refused the second time
			return send(moderator, "POST", fmt.Sprintf("%s/approve?version=%v", path, ask(t, env.testEnv, "GET", "/admin/api/"+path, nil)["version"]), nil)
		}, "Restored version"},
	} {
		env.whole(t, step.name, state, step.do)
		newest := revisionsOf(t, env.testEnv, "/admin/api/"+path)[0]
		if got := statuses([]map[string]any{newest}); !strings.HasPrefix(got, step.want) {
			t.Errorf("%s: the newest entry is %s, want %s", step.name, got, step.want)
		}
		if got := changesOf(t, env.testEnv, "/admin/api/"+path, "current", newest["id"]); got != "" {
			t.Errorf("%s: the newest entry is not the page: %s", step.name, got)
		}
	}

	env.server.JobsRunSince(time.Now())
	if code := save("Planned")(); code != http.StatusOK {
		t.Fatal(code)
	}
	if code := send(env.admin, "POST", path+"/schedule", map[string]string{"at": "2100-01-01T08:00:00Z"}); code != http.StatusOK {
		t.Fatal(code)
	}
	if err := env.db.Model(&page.Schedule{}).Where("page_id = ?", id).Update("at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	env.whole(t, "publishing it at its time", state, func() int {
		env.server.PublishDue(context.Background())
		if schedules, err := page.NewStore(env.db).Schedules(context.Background(), []uint{id}); err != nil || len(schedules) > 0 {
			return http.StatusInternalServerError // it is tried again
		}
		return http.StatusOK
	})
	if got := statuses(revisionsOf(t, env.testEnv, "/admin/api/"+path)[:1]); got != "Draft saved (published)" {
		t.Errorf("at its time the newest entry is %s", got)
	}

	// An editor may not publish, so the page comes back as a draft.
	setGroup(t, env.testEnv, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageDelete)
	if code := send(env.admin, "DELETE", path, nil); code != http.StatusOK {
		t.Fatal(code)
	}
	trashed := fmt.Sprintf("trash/%v/restore", ask(t, env.testEnv, "GET", "/admin/api/trash", nil)["newest"])
	env.whole(t, "bringing it back from the trash bin", pages, func() int { return send(env.editor, "POST", trashed, map[string]any{}) })
	if got := statuses(revisionsOf(t, env.testEnv, "/admin/api/"+path)[:1]); got != "Unpublished (unpublished)" {
		t.Errorf("after the trash bin the newest entry is %s", got)
	}
}

func TestASnippetIsStoredTogetherWithItsHistory(t *testing.T) {
	env := newCutting(t)
	const list = "/admin/api/snippets/test_authors"
	path := ""
	state := func() string {
		rows := ask(t, env.testEnv, "GET", list, nil)["rows"].([]any)
		if len(rows) == 0 {
			return "nothing"
		}
		path = fmt.Sprint(list, "/", rows[0].(map[string]any)["id"])
		return fmt.Sprint(rows, revisionsOf(t, env.testEnv, path))
	}
	send := func(method, path string, body any) func() int {
		return func() int {
			w, _ := doJSON(t, env.testEnv, method, path, env.admin, body)
			return w.Code
		}
	}
	env.whole(t, "creating it", state, send("POST", list, map[string]string{"name": "Ines"}))
	state()
	env.whole(t, "saving it", state, send("PUT", path, map[string]string{"name": "Ines Crane"}))
	rows := revisionsOf(t, env.testEnv, path)
	if len(rows) != 2 {
		t.Fatalf("after two saves the history has %s", statuses(rows))
	}
	first := rows[1]["id"]
	env.whole(t, "restoring a version", state, send("POST", fmt.Sprintf("%s/revisions/%v/restore", path, first), nil))
	want := fmt.Sprintf("Restored version #%v (published), <nil> (published), Created (published)", first)
	if got := statuses(revisionsOf(t, env.testEnv, path)); got != want {
		t.Errorf("the history has %s, want %s", got, want)
	}
}
