package admin_test

import (
	"fmt"
	"net/http"
	"testing"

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
		"taken":      {http.StatusConflict, "Another page here already uses this slug."},
		"wanted":     {http.StatusConflict, "The draft of “A page” already uses this slug."},
		"Not A Slug": {http.StatusBadRequest, "A slug may have only lowercase letters, digits, hyphens and underscores."},
	} {
		if code, out := create(slug); code != want.code || out["error"] != want.text || fmt.Sprint(out["fields"]) != "[slug]" {
			t.Errorf("slug %q: %d %v, want %d %q blaming slug", slug, code, out, want.code, want.text)
		}
	}
}
