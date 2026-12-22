package admin_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
)

func revisionsOf(t *testing.T, env *testEnv, path string) []map[string]any {
	t.Helper()
	w, out := doJSON(t, env, "GET", path+"/revisions", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("revisions of %s: %d %v", path, w.Code, out)
	}
	var rows []map[string]any
	for _, r := range out["revisions"].([]any) {
		rows = append(rows, r.(map[string]any))
	}
	return rows
}

func TestSnippetRestoreIsASave(t *testing.T) {
	env := newEnv(t)
	var saved []string
	hooks.BeforeSave(func(_ context.Context, a *author) error {
		if a.Name == "Restore Refused" {
			return errors.New("Not that name.")
		}
		return nil
	})
	hooks.AfterSave(func(_ context.Context, a *author) error {
		if a.Name == "Restore Me" {
			saved = append(saved, a.Name)
		}
		return nil
	})

	const path = "/admin/api/snippets/test_authors/1"
	if w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Restore Me"}); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"name": "Changed"}); w.Code != http.StatusOK {
		t.Fatalf("update: %d %v", w.Code, out)
	}
	first := revisionsOf(t, env, path)[1]["id"]
	if w, out := doJSON(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, first), env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("restore: %d %v", w.Code, out)
	}
	if fmt.Sprint(saved) != "[Restore Me Restore Me]" {
		t.Errorf("AfterSave heard %v, want the restore too", saved)
	}
	hits, err := search.NewSimpleBackend(env.db).Search(context.Background(), "restore", search.SearchOptions{})
	if err != nil || len(hits) != 1 {
		t.Errorf("the search does not know the restored name: %+v, %v", hits, err)
	}

	if err := env.db.Exec(`UPDATE revisions SET data = ? WHERE id = ?`, `{"name":"Restore Refused"}`, first).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, first), env.admin, nil)
	if w.Code != http.StatusUnprocessableEntity || out["error"] != "Not that name." {
		t.Errorf("a refused restore = %d %v", w.Code, out)
	}
}

func TestPageRevisionsAreTrimmed(t *testing.T) {
	env := newEnv(t)
	env.server.SetRevisionMaxPerObject(3)
	id := createPage(t, env, homePageID(t, env), "Often", "often")
	path := fmt.Sprintf("/admin/api/pages/%d", id)
	for i := range 5 {
		if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"title": fmt.Sprintf("Often %d", i), "slug": "often"}); w.Code != http.StatusOK {
			t.Fatalf("save: %d %v", w.Code, out)
		}
	}
	if n := len(revisionsOf(t, env, path)); n != 3 {
		t.Errorf("%d revisions are kept, want 3", n)
	}
}

func TestBulkUnpublishIsInTheHistory(t *testing.T) {
	env := newEnv(t)
	id := createPage(t, env, homePageID(t, env), "Seen", "seen")
	path := fmt.Sprintf("/admin/api/pages/%d", id)
	if code, _, out := bulk(t, env, env.admin, "publish", []uint{id}, nil); code != http.StatusOK {
		t.Fatalf("publish: %d %v", code, out)
	}
	if code, _, out := bulk(t, env, env.admin, "unpublish", []uint{id}, nil); code != http.StatusOK {
		t.Fatalf("unpublish: %d %v", code, out)
	}
	if got := revisionsOf(t, env, path)[0]["status"]; got != "unpublished" {
		t.Errorf("the newest revision is %v, want unpublished", got)
	}
}

func TestPublishingWhatCodeHasChanged(t *testing.T) {
	env := newEnv(t)
	id := newTestPage(t, env, "code")
	path := "/admin/api/pages/" + id
	doJSON(t, env, "PUT", path, env.admin, map[string]string{"title": "By the editor", "slug": "code"})
	versions := len(revisionsOf(t, env, path))
	pages := page.NewStore(env.db)
	obj, err := pages.GetDraft(t.Context(), mustID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	obj.GetBasePage().Title = "By an import"
	if err := pages.SavePage(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if w := doRaw(t, env, "POST", path+"/publish", env.admin); w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body)
		}
	}
	rows := revisionsOf(t, env, path)
	if len(rows) != versions+1 {
		t.Fatalf("%d versions, want one more than %d", len(rows), versions)
	}
	_, out := doJSON(t, env, "GET", fmt.Sprintf("%s/revisions/%v/compare", path, rows[0]["id"]), env.admin, nil)
	if out["has_changes"] != false {
		t.Errorf("the newest version differs from the live page: %v", out)
	}
}
