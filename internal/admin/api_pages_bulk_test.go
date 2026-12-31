package admin_test

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

const testPageType = "test.TestPage"

// homePageID creates a "home" page at the top level and returns its id.
func homePageID(t *testing.T, env *testEnv) uint {
	t.Helper()
	var root page.BasePage
	if err := env.db.Table("gotail_pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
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

// addPage creates a page of any type and returns its path in the API.
func addPage(t *testing.T, env *testEnv, parent uint, contentType, title, slug string) string {
	t.Helper()
	return fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(parent), "content_type": contentType, "title": title, "slug": slug})["id"])
}

type bulkResult struct {
	ID      float64
	Title   string
	OK      bool
	Error   string
	Message string
}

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

	for _, id := range ids {
		_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages/%d", id), env.admin, nil)
		page, _ := out["page"].(map[string]any)
		if live, _ := page["live"].(bool); !live {
			t.Errorf("page %d is not live after the bulk publish", id)
		}
	}
}

// Visitors may see when a page was published last, and signals may tell the world.
func TestBulkPublishLeavesAloneWhatIsOnlineAlready(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	online, draft := createPage(t, env, home, "Online", "online"), createPage(t, env, home, "Draft", "draft")
	published := func() (at time.Time) {
		t.Helper()
		if err := env.db.Table("gotail_pages").Where("id = ?", online).Select("last_published_at").Scan(&at).Error; err != nil {
			t.Fatal(err)
		}
		return at
	}
	if _, results, _ := bulk(t, env, env.admin, "publish", []uint{online}, nil); !results[0].OK {
		t.Fatal(results)
	}
	before := published()
	if _, results, _ := bulk(t, env, env.admin, "publish", []uint{online, draft}, nil); len(results) != 2 || !results[0].OK || !results[1].OK {
		t.Errorf("the answer is %+v", results)
	}
	if now := published(); !now.Equal(before) {
		t.Errorf("a page that was online already was published at %v, and now at %v", before, now)
	}
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/pages/%d", online), env.admin, map[string]string{"title": "Changed"}); w.Code != http.StatusOK {
		t.Fatalf("saving a draft: %d %v", w.Code, out)
	}
	if bulk(t, env, env.admin, "publish", []uint{online}, nil); published().Equal(before) {
		t.Error("its draft was not published")
	}
}

func TestBulkMoveUsesPageMove(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)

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
	under := pageIDs(t, env, kid)
	if len(under) != 1 || under[0] != grandchild {
		t.Errorf("the moved page's children are %v, want the grandchild", under)
	}
	pathOf := func(id uint) string {
		t.Helper()
		var p page.BasePage
		if err := env.db.First(&p, id).Error; err != nil {
			t.Fatal(err)
		}
		return string(p.Path)
	}
	if got := pathOf(kid) + " " + pathOf(grandchild); got != "root.home.kid root.home.kid.grandchild" {
		t.Errorf("after the move: %s", got)
	}

	code, results, _ = bulk(t, env, env.admin, "move", []uint{kid}, map[string]any{"parent": grandchild})
	if code != http.StatusOK {
		t.Fatalf("bulk move under a descendant: %d", code)
	}
	if len(results) != 1 || results[0].OK || results[0].Error == "" {
		t.Errorf("moving a page under its own child was reported as %+v", results)
	}

	// A destination that does not exist is refused once, and not for every page.
	if code, _, _ := bulk(t, env, env.admin, "move", []uint{kid}, map[string]any{"parent": 999999}); code != http.StatusNotFound {
		t.Errorf("missing destination: %d, want 404", code)
	}

	// No destination means the top level.
	code, results, body = bulk(t, env, env.admin, "move", []uint{kid}, nil)
	if code != http.StatusOK {
		t.Fatalf("move to the top level: %d %v", code, body)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("top-level move result: %+v", results)
	}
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
	if got := pathOf(second) + " " + pathOf(third) + " " + pathOf(kid) + " " + pathOf(grandchild); got != "root.second root.third root.kid root.kid.grandchild" {
		t.Errorf("at the top level: %s", got)
	}
}

// All actions share one route, so the handler checks the permission of each.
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

	if code, _, _ := bulk(t, env, mover, "publish", []uint{id}, nil); code != http.StatusForbidden {
		t.Errorf("publish without page:publish: %d, want 403", code)
	}
	if code, _, _ := bulk(t, env, mover, "delete", []uint{id}, nil); code != http.StatusForbidden {
		t.Errorf("delete without page:delete: %d, want 403", code)
	}
	if _, total := auditRows(t, env, env.admin, "action=access.denied"); total != 2 {
		t.Errorf("the two refusals have %d audit entries, want 2", total)
	}
	if code, results, body := bulk(t, env, mover, "move", []uint{id}, map[string]any{"parent": home}); code != http.StatusOK || len(results) != 1 || !results[0].OK {
		t.Errorf("move with page:move: %d %+v %v", code, results, body)
	}
	if code, _, _ := bulk(t, env, env.admin, "explode", []uint{id}, nil); code != http.StatusBadRequest {
		t.Errorf("unknown action: %d, want 400", code)
	}
}

func TestPublishNeedsTheRequiredFields(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	_, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(home), "content_type": "test.ReqPage", "title": "New", "slug": "new",
	})
	id := uint(out["id"].(float64))
	path := fmt.Sprintf("/admin/api/pages/%d", id)

	w, out := doJSON(t, env, "POST", path+"/publish", env.admin, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out), "headline") {
		t.Errorf("publish: %d %v", w.Code, out)
	}
	if _, results, _ := bulk(t, env, env.admin, "publish", []uint{id}, nil); results[0].OK || !strings.Contains(results[0].Error, "is required") {
		t.Errorf("bulk publish: %+v", results)
	}

	doJSON(t, env, "PUT", path, env.admin, map[string]string{"title": "New", "slug": "new", "headline": "Hello"})
	if w, out = doJSON(t, env, "POST", path+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Errorf("publish with a headline: %d %v", w.Code, out)
	}
}

func TestDeletingAPageTogetherWithOneBelowIt(t *testing.T) {
	env := newEnv(t)
	parent := createPage(t, env, homePageID(t, env), "Zebra parent", "parent")
	child := createPage(t, env, parent, "Zebra child", "child")
	_, results, _ := bulk(t, env, env.admin, "delete", []uint{parent, child, 999}, nil)
	if len(results) != 3 || !results[0].OK || !results[1].OK || results[1].Title != "Zebra child" || results[2].OK {
		t.Errorf("deleting a page, the one below it and one that never was: %+v", results)
	}
	if log := fmt.Sprint(ask(t, env, "GET", "/admin/api/audit", nil)["rows"]); !strings.Contains(log, "Deleted page “Zebra child”") {
		t.Errorf("the audit log lacks the page below: %s", log)
	}
}

func TestABulkActionIsBounded(t *testing.T) {
	env := newEnv(t)
	ids := make([]uint, 201)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	code, _, out := bulk(t, env, env.admin, "publish", ids, nil)
	if code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "at most 200") {
		t.Errorf("a bulk action on 201 pages: %d %v, want 400 and a limit", code, out)
	}
}
