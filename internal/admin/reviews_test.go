package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/rbac"
)

func TestReviewWorkflow(t *testing.T) {
	env := newEnv(t)
	editor, moderator := env.editor, addAccount(t, env, "mod@test.dev", rbac.RoleModerator)
	home := homePageID(t, env)
	call := func(session, method, path string, body any) (int, map[string]any) {
		t.Helper()
		w, out := doJSON(t, env, method, "/admin/api"+path, session, body)
		return w.Code, out
	}
	ok := func(session, method, path string, body any) map[string]any {
		t.Helper()
		code, out := call(session, method, path, body)
		if code >= 300 {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}
	refused := func(session, method, path string, body any, want int, text string) {
		t.Helper()
		if code, out := call(session, method, path, body); code != want || !strings.Contains(fmt.Sprint(out["error"]), text) {
			t.Errorf("%s %s: %d %v, want %d with %q", method, path, code, out, want, text)
		}
	}
	reviews := func(session string) string {
		t.Helper()
		out := ok(session, "GET", "/reviews", nil)
		var parts []string
		for _, kind := range []string{"waiting", "sent_back"} {
			for _, r := range out[kind].([]any) {
				row := r.(map[string]any)
				request := row["request"].(map[string]any)
				parts = append(parts, fmt.Sprintf("%s: %v (%v) by %v %q %q", kind, row["title"], row["location"], request["submitted_by"], fmt.Sprint(request["note"]), fmt.Sprint(request["comment"])))
			}
		}
		return strings.ReplaceAll(strings.Join(parts, ", "), "<nil>", "")
	}

	id := ok(editor, "POST", "/pages", map[string]string{"parent": fmt.Sprint(home), "content_type": "test.ReqPage", "title": "News", "slug": "news"})["id"]
	path := fmt.Sprintf("/pages/%v", id)
	refused(editor, "POST", path+"/publish", nil, http.StatusForbidden, "permission denied")
	refused(editor, "POST", path+"/submit", map[string]string{}, http.StatusBadRequest, "is required") // as publishing would be
	save := func(session, headline string) string {
		t.Helper()
		return ok(session, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": headline, "rating": "1"})["version"].(string)
	}
	save(editor, "") // a draft may be unfinished
	refused(editor, "POST", path+"/submit", map[string]string{}, http.StatusBadRequest, "Headline is required")
	refused(moderator, "POST", path+"/publish", map[string]string{}, http.StatusBadRequest, "Headline is required")
	save(editor, "First")
	ok(editor, "POST", path+"/submit", map[string]string{"note": "Please look"})
	refused(editor, "POST", path+"/submit", map[string]string{}, http.StatusBadRequest, "already")
	refused(editor, "POST", path+"/approve", map[string]string{}, http.StatusForbidden, "permission denied")
	refused(editor, "POST", path+"/send-back", map[string]string{"comment": "No"}, http.StatusForbidden, "permission denied")

	if got := reviews(editor); got != "" {
		t.Errorf("the editor has to decide about %s", got)
	}
	if got, want := reviews(moderator), `waiting: News (Home) by Ed Itor "Please look" ""`; got != want {
		t.Errorf("the moderator sees %s, want %s", got, want)
	}
	if rows := ok(editor, "GET", fmt.Sprintf("/pages?parent_id=%d", home), nil)["rows"].([]any); rows[0].(map[string]any)["review"] != "waiting" {
		t.Errorf("the list does not mark the page: %v", rows[0])
	}
	if rows := ok(editor, "GET", "/dashboard", nil)["edited"].([]any); rows[0].(map[string]any)["review"] != "waiting" {
		t.Errorf("the dashboard does not mark the page: %v", rows[0])
	}

	refused(moderator, "POST", path+"/send-back", map[string]string{"comment": " "}, http.StatusBadRequest, "Say what has to change")
	ok(moderator, "POST", path+"/send-back", map[string]string{"comment": "A source, please"})
	if got, want := reviews(editor), `sent_back: News (Home) by Ed Itor "Please look" "A source, please"`; got != want {
		t.Errorf("the editor sees %s, want %s", got, want)
	}
	if review := ok(editor, "GET", path, nil)["review"].(map[string]any); review["status"] != "rejected" || review["decided_by"] != "Mod" && review["decided_by"] != "mod@test.dev" || review["own"] != true {
		t.Errorf("the editor's page says %v", review)
	}

	seen := save(editor, "Second")
	ok(editor, "POST", path+"/submit", map[string]string{"note": "With a source"})
	if got := ok(moderator, "GET", path, nil)["version"]; got != seen {
		t.Fatalf("the reviewer opens version %v, want %v", got, seen)
	}
	newer := save(editor, "Third") // while it waits
	refused(moderator, "POST", path+"/approve", nil, http.StatusBadRequest, "which version")
	refused(moderator, "POST", path+"/approve?version=", nil, http.StatusBadRequest, "which version")
	refused(moderator, "POST", path+"/approve?version="+seen, nil, http.StatusPreconditionFailed, "has changed since you opened it")
	refused(moderator, "POST", path+"/send-back?version="+seen, map[string]string{"comment": "No"}, http.StatusPreconditionFailed, "has changed since you opened it")
	ok(moderator, "POST", path+"/approve?version="+newer, nil)
	if out := ok(editor, "GET", path, nil); out["review"] != nil || out["page"].(map[string]any)["live"] != true {
		t.Errorf("after the approval: %v, %v", out["review"], out["page"])
	}
	refused(moderator, "POST", path+"/approve?version="+newer, nil, http.StatusBadRequest, "not waiting")
	refused(editor, "POST", path+"/submit", map[string]string{}, http.StatusBadRequest, "nothing to review")

	own := save(moderator, "Fourth")
	ok(moderator, "POST", path+"/submit", map[string]string{})
	refused(moderator, "POST", path+"/approve?version="+own, nil, http.StatusBadRequest, "Somebody else")
	ok(moderator, "POST", path+"/publish", nil)
	if got := reviews(env.admin); got != "" {
		t.Errorf("publishing leaves a request open: %s", got)
	}

	refused(editor, "DELETE", path, nil, http.StatusBadRequest, "may not take it offline")
	refused(editor, "DELETE", fmt.Sprintf("/pages/%d", home), nil, http.StatusBadRequest, "may not take it offline") // it has one below
	_, results, _ := bulk(t, env, editor, "move", []uint{mustID(t, fmt.Sprint(id))}, nil)
	if results[0].OK || !strings.Contains(results[0].Error, "may not change its address") {
		t.Errorf("an editor moves a published page: %+v", results)
	}
	draft := createPage(t, env, home, "Draft", "draft")
	ok(editor, "DELETE", fmt.Sprintf("/pages/%d", draft), nil)

	var story []string
	for _, r := range ok(editor, "GET", path+"/reviews", nil)["reviews"].([]any) {
		r := r.(map[string]any)
		story = append(story, fmt.Sprintf("%v %v by %v", r["submitted_by"], r["status"], r["decided_by"]))
	}
	if got, want := strings.Join(story, ", "), "mod@test.dev withdrawn by mod@test.dev, Ed Itor approved by mod@test.dev, Ed Itor withdrawn by mod@test.dev"; got != want {
		t.Errorf("the reviews of the page: %s, want %s", got, want)
	}
	log := ok(env.admin, "GET", "/audit?per_page=100", nil)["rows"].([]any)
	var said []string
	for _, e := range log {
		if e := e.(map[string]any); e["failed"] == false {
			said = append(said, fmt.Sprint(e["summary"]))
		}
	}
	for _, want := range []string{"Asked for a review of page “News”", "Sent back page “News”", "Approved page “News”"} {
		if !strings.Contains(strings.Join(said, "\n"), want) {
			t.Errorf("the audit log lacks %q", want)
		}
	}
}

func TestAnEditorKeepsTheAddressOfPublishedPages(t *testing.T) {
	env := newEnv(t)
	section := createPage(t, env, homePageID(t, env), "Section", "section")
	path, child := fmt.Sprint("/admin/api/pages/", section), createPage(t, env, section, "Child", "child")
	values := formValues(ask(t, env, "GET", path, nil))
	values["slug"] = "renamed"
	rename := func(session string, want int) {
		t.Helper()
		if w, out := doJSON(t, env, "PUT", path, session, values); w.Code != want || want >= 300 && !strings.Contains(fmt.Sprint(out["error"]), "may not change its address") {
			t.Errorf("renaming: %d %v, want %d", w.Code, out, want)
		}
	}
	rename(env.editor, http.StatusOK) // nothing is online yet
	ask(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/publish", child), nil)
	values["slug"] = "section"
	rename(env.editor, http.StatusBadRequest)
	first := revisionsOf(t, env, path)[1]["id"]
	if w, out := doJSON(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, first), env.editor, nil); w.Code != http.StatusBadRequest {
		t.Errorf("restoring the old address: %d %v", w.Code, out)
	}
	values["slug"], values["title"] = "renamed", "Another title"
	rename(env.editor, http.StatusOK)
	values["slug"] = "section"
	rename(env.admin, http.StatusOK)
	if url := ask(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", child), nil)["page"].(map[string]any)["url"]; url != "/home/section/child" {
		t.Errorf("the page below is at %v", url)
	}
}
