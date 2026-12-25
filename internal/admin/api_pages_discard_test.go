package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

func TestDiscardingADraftGoesBackToThePublishedPage(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	save := func(session, headline string) any {
		t.Helper()
		values := formValues(ask(t, env, "GET", path, nil))
		values["headline"], values["rating"] = headline, "3"
		w, out := doJSON(t, env, "PUT", path, session, values)
		if w.Code != http.StatusOK {
			t.Fatalf("saving: %d %v", w.Code, out)
		}
		return out["version"]
	}
	discard := func(session, query string) (int, string) {
		t.Helper()
		w, out := doJSON(t, env, "POST", path+"/discard"+query, session, nil)
		return w.Code, fmt.Sprint(out["error"])
	}
	save(env.admin, "Online")
	if code, problem := discard(env.editor, ""); code != http.StatusBadRequest || !strings.Contains(problem, "not published") {
		t.Errorf("a page that was never online: %d %s", code, problem)
	}
	ask(t, env, "POST", path+"/publish", nil)
	if code, problem := discard(env.editor, ""); code != http.StatusBadRequest || !strings.Contains(problem, "nothing to discard") {
		t.Errorf("without a draft: %d %s", code, problem)
	}

	seen := save(env.editor, "Draft")
	if w, out := doJSON(t, env, "POST", path+"/submit", env.editor, map[string]string{"note": "Please"}); w.Code != http.StatusOK {
		t.Fatalf("submitting: %d %v", w.Code, out)
	}
	newer := save(env.admin, "Better draft")
	if code, _ := discard(env.editor, fmt.Sprint("?version=", seen)); code != http.StatusPreconditionFailed {
		t.Errorf("discarding what somebody else has changed: %d", code)
	}
	if code, problem := discard(env.editor, fmt.Sprint("?version=", newer)); code != http.StatusOK {
		t.Fatalf("discarding: %d %s", code, problem)
	}

	now := ask(t, env, "GET", path, nil)
	row := now["page"].(map[string]any)
	if got := fieldByName(t, now, "headline")["value"]; got != "Online" || row["live"] != true || row["has_unpublished_changes"] != nil || now["review"] != nil {
		t.Errorf("afterwards the page has %v: %v, review %v", got, row, now["review"])
	}
	if last := now["changed"].(map[string]any); last["by"] != "Ed Itor" {
		t.Errorf("the last change is %v", last)
	}
	history := ask(t, env, "GET", path+"/revisions", nil)
	rows := revisionsOf(t, env, path)
	if got := statuses(rows[:3]); got != "Draft discarded (published), Draft saved (published + draft), Draft saved (published + draft)" {
		t.Errorf("the history has %s", got)
	}
	if history["published_id"] != rows[0]["id"] {
		t.Errorf("online is version %v, want the newest: %v", history["published_id"], rows[0]["id"])
	}
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); !strings.Contains(got, "Better draft > Online") {
		t.Errorf("the entry has changed %q", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, rows[1]["id"]), nil)
	if got := fieldByName(t, ask(t, env, "GET", path, nil), "headline")["value"]; got != "Better draft" {
		t.Errorf("the draft comes back from the history as %v", got)
	}

	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPagePublish)
	if code, _ := discard(env.editor, ""); code != http.StatusForbidden {
		t.Errorf("without page:edit: %d", code)
	}
	log := fmt.Sprint(ask(t, env, "GET", "/admin/api/audit?per_page=100&action=page.discard", nil)["rows"])
	for _, want := range []string{"Discarded the draft of page “News”", "Could not discard the draft of page “News”"} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log lacks %q: %s", want, log)
		}
	}
}

func TestADraftThatCodeHasWrittenIsInTheHistoryOnceItIsDiscarded(t *testing.T) {
	env := newEnv(t)
	env.server.RevisionMax = 2 // the least that an app has
	path := newsPage(t, env)
	values := formValues(ask(t, env, "GET", path, nil))
	values["headline"], values["rating"] = "Online", "3"
	ask(t, env, "PUT", path, values)
	ask(t, env, "POST", path+"/publish", nil)
	ctx, pages := context.Background(), page.NewStore(env.db)
	var id uint
	if _, err := fmt.Sscanf(path, "/admin/api/pages/%d", &id); err != nil {
		t.Fatal(err)
	}
	p, err := pages.GetDraft(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	p.(*reqPage).Headline = "By code"
	if err := pages.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	ask(t, env, "POST", path+"/discard", nil)
	rows := revisionsOf(t, env, path)
	if got := changesOf(t, env, path, "previous", rows[0]["id"]); !strings.Contains(got, "By code > Online") {
		t.Errorf("the history does not have the draft: %q, %s", got, statuses(rows))
	}
}
