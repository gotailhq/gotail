package admin_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

// Restoring needs only the permission to edit, so it must not publish.
func TestRestoreDoesNotPublish(t *testing.T) {
	env := newEnv(t)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageEdit)
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": "0", "content_type": "test.StreamPage", "title": "First", "slug": "history",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(out["id"])
	api := "/admin/api/pages/" + id
	ok := func(method, path, cookie string, body any) map[string]any {
		t.Helper()
		w, out := doJSON(t, env, method, path, cookie, body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return out
	}
	stored := func() page.BasePage {
		t.Helper()
		var p page.BasePage
		if err := env.db.First(&p, id).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := fmt.Sprint(revisionsOf(t, env, api)[0]["id"])

	ok("POST", api+"/revisions/"+first+"/restore", env.editor, nil)
	if stored().Live {
		t.Fatal("restoring a revision published an unpublished page")
	}

	ok("PUT", api, env.admin, map[string]string{"title": "Second", "slug": "history"})
	ok("POST", api+"/publish", env.admin, nil)
	ok("POST", api+"/revisions/"+first+"/restore", env.editor, nil)
	if p := stored(); p.Title != "Second" || !p.HasUnpublishedChanges {
		t.Errorf("after an editor restored a revision the live title is %q, unpublished changes %v", p.Title, p.HasUnpublishedChanges)
	}
	out = ok("GET", api, env.editor, nil)
	if title := fieldByName(t, out, "title")["value"]; title != "First" {
		t.Errorf("the editor shows title %v, want First", title)
	}
	if newest := revisionsOf(t, env, api)[0]; newest["status"] != "published + draft" || newest["created_by"] != "Ed Itor" {
		t.Errorf("the restore is not the newest entry of the history: %v", newest)
	}
	if w, _ := doJSON(t, env, "POST", api+"/publish", env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("an editor could publish: %d", w.Code)
	}
}

// Somebody who is called away in the middle of a quote can save it. Publishing asks for the rest.
func TestADraftMayHaveAnUnfinishedBlock(t *testing.T) {
	env, api := newPreviewEnv(t)
	form := func(blocks ...map[string]any) map[string]string {
		return map[string]string{"title": "Concert", "slug": "concert", "body": streamBodyJSON(append([]map[string]any{{"type": "rich_text", "value": "<p>Doors at six</p>"}}, blocks...)...)}
	}
	quote := func(text string) map[string]any {
		return map[string]any{"type": "block_quote", "value": map[string]string{"content": text, "citation": "Ines"}}
	}
	link := keepPreview(t, env, env.admin, api, form(quote("Come")))
	body := func() string { return fmt.Sprint(fieldByName(t, ask(t, env, "GET", api, nil), "body")["value"]) }
	refused := func(method, path string, form any, code int, want string) {
		t.Helper()
		if w, out := doJSON(t, env, method, api+path, env.admin, form); w.Code != code || out["error"] != want || fmt.Sprint(out["fields"]) != "[body]" {
			t.Errorf("%s %s: %d %v, want %q", method, path, w.Code, out, want)
		}
	}

	ask(t, env, "PUT", api, form(quote("")))
	if stored := body(); !strings.Contains(stored, "Ines") {
		t.Fatalf("the draft has %s", stored)
	}
	if shown := behind(t, env, link).Body.Blocks(); len(shown) != 1 || shown[0].Type() != "rich_text" {
		t.Errorf("the preview shows %v", shown)
	}
	var asked concertPage
	at, _ := url.Parse(link)
	if err := env.db.Scopes(page.Preview(at.Query().Get("token"))).First(&asked).Error; err != nil || len(asked.Body.Blocks()) != 1 {
		t.Errorf("a query for the preview gets %v, %v", asked.Body.Blocks(), err)
	}
	const why = "Body is not valid: block 2 (Quote): the quote is empty."
	refused("POST", "/publish", nil, http.StatusBadRequest, why)
	refused("POST", "/submit", map[string]string{}, http.StatusBadRequest, why)
	env.server.JobsRunSince(time.Now())
	refused("POST", "/schedule", map[string]string{"at": "2099-01-01T10:00:00Z"}, http.StatusBadRequest, why)
	refused("PUT", "", form(quote(""), map[string]any{"type": "gone", "value": 1}), http.StatusBadRequest, "Body is not valid: block 3: the type “gone” cannot be used here.")

	unfinished := fmt.Sprint(revisionsOf(t, env, api)[0]["id"])
	ask(t, env, "PUT", api, form(quote("Come early")))
	ask(t, env, "POST", api+"/publish", nil)
	ask(t, env, "POST", api+"/revisions/"+unfinished+"/restore", nil)
	if stored := body(); !strings.Contains(stored, "Ines") || strings.Contains(stored, "early") {
		t.Errorf("the restored draft has %s", stored)
	}
	refused("POST", "/publish", nil, http.StatusBadRequest, why)
}

// The type of a page is missing when the program has gone back to an older version, and it may come again.
func TestADraftStaysWhileTheTypeOfItsPageIsMissing(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": "Online"})
	ask(t, env, "POST", path+"/publish", nil)
	ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": "Draft"})
	ask(t, env, "POST", path+"/unpublish", nil)
	version := revisionsOf(t, env, path)[0]["id"]
	setType := func(from, to string) {
		t.Helper()
		for _, table := range []string{"gotail_pages", "gotail_revisions"} {
			if err := env.db.Exec("UPDATE "+table+" SET content_type = ? WHERE content_type = ?", to, from).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	setType("test.ReqPage", "test.Gone")
	for name, why := range map[string]string{
		"saving":    refusal(t, env, "PUT", path, map[string]string{"title": "Old news", "slug": "news"}),
		"restoring": refusal(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, version), nil),
	} {
		if why != "The project no longer has the type of this page. It can only be moved or deleted." {
			t.Errorf("%s: the answer is %q", name, why)
		}
	}
	setType("test.Gone", "test.ReqPage")
	form := ask(t, env, "GET", path, nil)
	if title, headline := fieldByName(t, form, "title")["value"], fieldByName(t, form, "headline")["value"]; title != "News" || headline != "Draft" {
		t.Errorf("once the type is back, the editor has %v with the headline %v", title, headline)
	}
}

func TestTakenSlugBlamesTheSlugField(t *testing.T) {
	env := newEnv(t)
	create := func(slug string) (int, map[string]any) {
		w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
			"parent": "0", "content_type": "test.StreamPage", "title": "A page", "slug": slug,
		})
		return w.Code, out
	}
	code, out := create("taken")
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	api := fmt.Sprintf("/admin/api/pages/%v", out["id"])
	form := map[string]string{"title": "A page", "slug": "taken"}
	if w, out := doJSON(t, env, "POST", api+"/publish", env.admin, form); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %v", w.Code, out)
	}
	form["slug"] = "wanted"
	if w, out := doJSON(t, env, "PUT", api, env.admin, form); w.Code != http.StatusOK {
		t.Fatalf("save a draft: %d %v", w.Code, out)
	}
	for slug, want := range map[string]struct {
		code int
		text string
	}{
		"taken":      {http.StatusConflict, `Another page here already uses the "taken" slug.`},
		"wanted":     {http.StatusConflict, "The draft of “A page” already uses this slug."},
		"Not A Slug": {http.StatusBadRequest, "A slug may have only lowercase letters, digits, hyphens and underscores."},
	} {
		if code, out := create(slug); code != want.code || out["error"] != want.text || fmt.Sprint(out["fields"]) != "[slug]" {
			t.Errorf("slug %q: %d %v, want %d %q blaming slug", slug, code, out, want.code, want.text)
		}
	}
}
