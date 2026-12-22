package admin_test

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
)

// testPageType is the registered page type these tests create.
const testPageType = "test.TestPage"

// homePageID makes a "home" page under the abstract root and returns its id.
// Most screens hang from it, and it is the destination the move tests use.
func homePageID(t *testing.T, env *testEnv) uint {
	t.Helper()
	var root page.BasePage
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
		t.Fatalf("no abstract root: %v", err)
	}
	_, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent":       strconv.FormatUint(uint64(root.ID), 10),
		"content_type": testPageType, "title": "Home", "slug": "home",
	})
	id, ok := out["id"].(float64)
	if !ok {
		t.Fatalf("creating home returned %v", out)
	}
	return uint(id)
}

// createPage adds a page under parent and returns its id.
func createPage(t *testing.T, env *testEnv, parent uint, title, slug string) uint {
	t.Helper()
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent":       strconv.FormatUint(uint64(parent), 10),
		"content_type": testPageType, "title": title, "slug": slug,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create %s: %d %v", slug, w.Code, out)
	}
	return uint(out["id"].(float64))
}

// bulkResult is one row of a bulk action's answer.
type bulkResult struct {
	ID      float64
	Title   string
	OK      bool
	Error   string
	Message string
}

// bulk runs a bulk action and returns the per-page results.
func bulk(t *testing.T, env *testEnv, cookie, action string, ids []uint, extra map[string]any) (int, []bulkResult, map[string]any) {
	t.Helper()
	body := map[string]any{"action": action, "ids": ids}
	for k, v := range extra {
		body[k] = v
	}
	w, out := doJSON(t, env, "POST", "/admin/api/pages/bulk", cookie, body)
	raw, _ := out["results"].([]any)
	results := make([]bulkResult, 0, len(raw))
	for _, r := range raw {
		m, _ := r.(map[string]any)
		res := bulkResult{}
		res.ID, _ = m["id"].(float64)
		res.Title, _ = m["title"].(string)
		res.OK, _ = m["ok"].(bool)
		res.Error, _ = m["error"].(string)
		res.Message, _ = m["message"].(string)
		results = append(results, res)
	}
	return w.Code, results, out
}

// pageIDs lists the ids of the pages directly under the given parent.
func pageIDs(t *testing.T, env *testEnv, parentID uint) []uint {
	t.Helper()
	_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages?parent_id=%d", parentID), env.admin, nil)
	rows, _ := out["rows"].([]any)
	var ids []uint
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok {
			if id, ok := m["id"].(float64); ok {
				ids = append(ids, uint(id))
			}
		}
	}
	return ids
}

// TestBulkPublishReportsEachPage: a bulk action answers per page, so one page
// that cannot be done does not hide what happened to the others.
func TestBulkPublishReportsEachPage(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)

	ids := []uint{
		createPage(t, env, home, "Draft 1", "draft-1"),
		createPage(t, env, home, "Draft 2", "draft-2"),
		createPage(t, env, home, "Draft 3", "draft-3"),
	}

	code, results, _ := bulk(t, env, env.admin, "publish", ids, nil)
	if code != http.StatusOK {
		t.Fatalf("bulk publish: %d", code)
	}
	if len(results) != 3 {
		t.Fatalf("%d results for 3 pages", len(results))
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("page %v was not published: %s", r.ID, r.Error)
		}
	}

	// They are live now.
	for _, id := range ids {
		_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", id), env.admin, nil)
		page, _ := out["page"].(map[string]any)
		if live, _ := page["live"].(bool); !live {
			t.Errorf("page %d is not live after the bulk publish", id)
		}
	}
}

// TestBulkMoveUsesPageMove: moving several pages at once is page:move, and a
// group without it is refused before anything moves.
func TestBulkMoveUsesPageMove(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)

	// A section to move things into, and a page with a child of its own: moving
	// the page moves its children with it.
	section := createPage(t, env, home, "Section", "section")
	kid := createPage(t, env, section, "Kid", "kid")
	grandchild := createPage(t, env, kid, "Grandchild", "grandchild")

	code, results, body := bulk(t, env, env.admin, "move", []uint{kid}, map[string]any{"parent": home})
	if code != http.StatusOK {
		t.Fatalf("bulk move: %d %v", code, body)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("move result: %+v", results)
	}

	// It really moved: the section has no children left and home has the page.
	if got := pageIDs(t, env, section); len(got) != 0 {
		t.Errorf("the section still has %d children", len(got))
	}
	moved := false
	for _, id := range pageIDs(t, env, home) {
		if id == kid {
			moved = true
		}
	}
	if !moved {
		t.Error("the page is not under its new parent")
	}
	// Its child came along, under it rather than left behind.
	under := pageIDs(t, env, kid)
	if len(under) != 1 || under[0] != grandchild {
		t.Errorf("the moved page's children are %v, want the grandchild", under)
	}
	// The paths followed: a child's URL is the parent's URL plus its slug.
	for _, want := range []struct {
		id   uint
		path string
	}{
		{kid, "root.home.kid"},
		{grandchild, "root.home.kid.grandchild"},
	} {
		_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", want.id), env.admin, nil)
		page, _ := out["page"].(map[string]any)
		if path, _ := page["path"].(string); path != want.path {
			t.Errorf("page %d path = %q, want %q", want.id, path, want.path)
		}
	}

	// A page cannot move under its own descendant: the child would be left
	// inside the thing being moved out of.
	code, results, _ = bulk(t, env, env.admin, "move", []uint{kid}, map[string]any{"parent": grandchild})
	if code != http.StatusOK {
		t.Fatalf("bulk move under a descendant: %d", code)
	}
	if len(results) != 1 || results[0].OK || results[0].Error == "" {
		t.Errorf("moving a page under its own child was reported as %+v", results)
	}

	// A destination that does not exist is a bad request, not one failure per page.
	if code, _, _ := bulk(t, env, env.admin, "move", []uint{kid}, map[string]any{"parent": 999999}); code != http.StatusBadRequest {
		t.Errorf("missing destination: %d, want 400", code)
	}

	// No destination at all is the top level, so a page can be taken back out of
	// the tree it was in — with its child.
	code, results, body = bulk(t, env, env.admin, "move", []uint{kid}, nil)
	if code != http.StatusOK {
		t.Fatalf("move to the top level: %d %v", code, body)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("top-level move result: %+v", results)
	}
	// Several pages of one type move as one operation, each with its own answer.
	second := createPage(t, env, home, "Second", "second")
	third := createPage(t, env, home, "Third", "third")
	code, results, body = bulk(t, env, env.admin, "move", []uint{second, third}, nil)
	if code != http.StatusOK || len(results) != 2 {
		t.Fatalf("moving two pages at once: %d %+v %v", code, results, body)
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("page %v was not moved: %s", r.ID, r.Error)
		}
	}
	for _, r := range results {
		_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", uint(r.ID)), env.admin, nil)
		row, _ := out["page"].(map[string]any)
		if path, _ := row["path"].(string); !strings.HasPrefix(path, "root.") || strings.Contains(strings.TrimPrefix(path, "root."), ".") {
			t.Errorf("page %v path = %q, want a top-level path", r.ID, path)
		}
	}
	for _, want := range []struct {
		id   uint
		path string
	}{
		{kid, "root.kid"},
		{grandchild, "root.kid.grandchild"},
	} {
		_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", want.id), env.admin, nil)
		row, _ := out["page"].(map[string]any)
		if path, _ := row["path"].(string); path != want.path {
			t.Errorf("page %d path = %q, want %q", want.id, path, want.path)
		}
	}
}

// TestBulkActionNeedsItsOwnPermission: the action names the permission, so a
// group that may edit pages can move but not publish.
func TestBulkActionNeedsItsOwnPermission(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	id := createPage(t, env, home, "Draft", "draft")

	if w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "movers", "display_name": "Movers",
		"permissions": []string{rbac.PermAdminAccess.Key(), rbac.PermPageView.Key(), rbac.PermPageEdit.Key(), rbac.PermPageMove.Key()},
	}); w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("create group: %d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "mover@test.dev", "password": "pw-mover", "role": "movers", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create account: %d %v", w.Code, out)
	}
	mover := signIn(t, env, "mover@test.dev", "pw-mover")

	// publish is not in the group.
	if code, _, _ := bulk(t, env, mover, "publish", []uint{id}, nil); code != http.StatusForbidden {
		t.Errorf("publish without page:publish: %d, want 403", code)
	}
	// delete is not either.
	if code, _, _ := bulk(t, env, mover, "delete", []uint{id}, nil); code != http.StatusForbidden {
		t.Errorf("delete without page:delete: %d, want 403", code)
	}
	// move is.
	if code, results, body := bulk(t, env, mover, "move", []uint{id}, map[string]any{"parent": home}); code != http.StatusOK || len(results) != 1 || !results[0].OK {
		t.Errorf("move with page:move: %d %+v %v", code, results, body)
	}
	// An action that does not exist is refused rather than ignored.
	if code, _, _ := bulk(t, env, env.admin, "explode", []uint{id}, nil); code != http.StatusBadRequest {
		t.Errorf("unknown action: %d, want 400", code)
	}
}
