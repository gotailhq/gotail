package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/redirect"
)

// redirectRows pulls the "redirects" array out of a list response.
func redirectRows(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["redirects"].([]any)
	if !ok {
		t.Fatalf("response has no redirects array: %v", out)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("redirect row is not an object: %v", r)
		}
		rows = append(rows, m)
	}
	return rows
}

// createTestSite makes a top-level Home page, publishes it, and points a site
// at it. A redirect needs both: a path is a path on a site, and a page
// destination has to be inside the site's tree — a page beside the root serves
// no URL at all.
func createTestSite(t *testing.T, env *testEnv) (siteID, homeID string) {
	t.Helper()
	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "test.TestPage", "title": "Home", "slug": "home"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create home: %d %v", w.Code, out)
	}
	homeID = strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages/"+homeID+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish home: %d", w.Code)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/sites", env.admin,
		map[string]any{"hostname": "example.com", "root_page": homeID, "is_default_site": true})
	if w.Code != http.StatusCreated {
		t.Fatalf("create site: %d %v", w.Code, out)
	}
	return strconv.FormatFloat(out["id"].(float64), 'f', -1, 64), homeID
}

// TestRedirectsAPI covers the screen behind the redirects section: add, list,
// edit, delete, and the refusals that keep the table meaningful.
func TestRedirectsAPI(t *testing.T) {
	env := newEnv(t)
	siteID, homeID := createTestSite(t, env)

	// A page to redirect to, created through the API like any other. It is a
	// child of the site's root, because that is what a URL needs.
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": homeID, "content_type": "test.TestPage", "title": "About", "slug": "about"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	pageID := fmt.Sprint(int(out["id"].(float64)))
	w, _ = doJSON(t, env, "POST", "/admin/api/pages/"+pageID+"/publish", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}

	// The new form offers the sites and the pages, and pre-fills a path.
	w, out = doJSON(t, env, "GET", "/admin/api/redirects/new?path=%2Fabout-us", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new form: %d %s", w.Code, w.Body.String())
	}
	if got := fieldByName(t, out, "old_path")["value"]; fmt.Sprint(got) != "/about-us" {
		t.Errorf("old_path prefill = %v, want /about-us", got)
	}
	// The page select offers nothing: the destination is a chooser, so the form
	// describes it as one and the SPA renders the admin's own page picker —
	// which searches and pages through the tree instead of listing every page
	// in a dropdown.
	pageField := fieldByName(t, out, "page")
	if fmt.Sprint(pageField["kind"]) != "chooser" {
		t.Errorf("the page field kind = %v, want chooser", pageField["kind"])
	}
	if opts, _ := pageField["options"].([]any); len(opts) != 0 {
		t.Errorf("the chooser carries %d options", len(opts))
	}

	// Create: a permanent redirect from an old path to the page.
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/about-us", "page": pageID, "url": "", "temporary": "false"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create redirect: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(int(out["id"].(float64)))

	// It lists with the destination resolved, so the screen can show the title
	// and where it leads without a second request.
	w, out = doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	rows := redirectRows(t, out)
	if len(rows) != 1 {
		t.Fatalf("listed %d redirects, want 1", len(rows))
	}
	row := rows[0]
	if fmt.Sprint(row["old_path"]) != "/about-us" || fmt.Sprint(row["to_kind"]) != "page" || fmt.Sprint(row["to"]) != "About" {
		t.Errorf("row = %v", row)
	}
	if fmt.Sprint(row["to_url"]) != "/about" {
		t.Errorf("to_url = %v, want /about", row["to_url"])
	}
	if fmt.Sprint(row["temporary"]) != "false" {
		t.Errorf("temporary = %v, want false", row["temporary"])
	}

	// A second redirect on the same path is a conflict, and so is a path a live
	// page already serves.
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "about-us/", "url": "/x"})
	if w.Code != http.StatusConflict {
		t.Errorf("duplicate path = %d %v, want 409", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/about", "url": "/x"})
	if w.Code != http.StatusConflict {
		t.Errorf("a live page's path = %d %v, want 409", w.Code, out)
	}
	// A shape that cannot work is a bad request.
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/both", "page": pageID, "url": "/x"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("two destinations = %d %v, want 400", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/nothing", "url": ""})
	if w.Code != http.StatusBadRequest {
		t.Errorf("no destination = %d %v, want 400", w.Code, out)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/junk", "url": "not a url"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("a junk URL = %d %v, want 400", w.Code, out)
	}

	// The edit form carries the redirect and its destination, with the current
	// page as the chooser's value — that is what the picker resolves into a
	// title, and what a save without touching it sends back.
	w, out = doJSON(t, env, "GET", "/admin/api/redirects/"+id, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("edit form: %d %s", w.Code, w.Body.String())
	}
	if got := fmt.Sprint(fieldByName(t, out, "page")["value"]); got != pageID {
		t.Errorf("the page field value = %q, want %q", got, pageID)
	}
	if fmt.Sprint(out["redirect"].(map[string]any)["old_path"]) != "/about-us" {
		t.Errorf("edit form redirect = %v", out["redirect"])
	}

	// Update: the destination becomes a URL, and the path it answers for does
	// not change even though the body tries to move it.
	w, _ = doJSON(t, env, "PUT", "/admin/api/redirects/"+id, env.admin,
		map[string]string{"old_path": "/elsewhere", "page": "", "url": "https://example.com/pricing", "temporary": "true"})
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	stored, err := redirect.NewStore(env.db).Get(context.Background(), mustID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if stored.OldPath != "/about-us" {
		t.Errorf("update moved the path to %q", stored.OldPath)
	}
	if stored.URL != "https://example.com/pricing" || !stored.Temporary || stored.PageID != nil {
		t.Errorf("update left %+v", stored)
	}

	// Delete, and the list is empty again.
	w, _ = doJSON(t, env, "DELETE", "/admin/api/redirects/"+id, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	if rows := redirectRows(t, out); len(rows) != 0 {
		t.Errorf("after delete: %v", rows)
	}

	// Reading needs settings:view, and writing needs settings:edit. An editor
	// holds neither.
	w, _ = doJSON(t, env, "GET", "/admin/api/redirects", env.editor, nil)
	if w.Code != http.StatusForbidden {
		t.Errorf("editor list = %d, want 403", w.Code)
	}
	w, _ = doJSON(t, env, "POST", "/admin/api/redirects", env.editor,
		map[string]string{"site": siteID, "old_path": "/nope", "url": "/x"})
	if w.Code != http.StatusForbidden {
		t.Errorf("editor create = %d, want 403", w.Code)
	}
}

// TestRedirectsCleanedUpOnPageDelete covers the one automatic thing that
// happens to a redirect: when its destination page goes, so does it. A redirect
// promising a page that is not there is worse than no redirect.
func TestRedirectsCleanedUpOnPageDelete(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	siteID, homeID := createTestSite(t, env)

	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": homeID, "content_type": "test.TestPage", "title": "Doomed", "slug": "doomed"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	pageID := mustID(t, fmt.Sprint(int(out["id"].(float64))))

	// A page that is not published cannot be a destination, so publish it
	// first: the cleanup is about the page going away, not about it being a
	// draft.
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages/"+fmt.Sprint(pageID)+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish: %d", w.Code)
	}
	w, _ = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/doomed-old", "page": fmt.Sprint(pageID)})
	if w.Code != http.StatusCreated {
		t.Fatalf("create redirect: %d %s", w.Code, w.Body.String())
	}

	if n, err := redirect.NewStore(env.db).CountByPage(ctx, pageID); err != nil || n != 1 {
		t.Fatalf("redirects pointing at the page = %d (%v), want 1", n, err)
	}

	if w, _ := doJSON(t, env, "DELETE", "/admin/api/pages/"+fmt.Sprint(pageID), env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete page: %d", w.Code)
	}
	if n, err := redirect.NewStore(env.db).CountByPage(ctx, pageID); err != nil || n != 0 {
		t.Errorf("redirects left pointing at a deleted page = %d (%v), want 0", n, err)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	if rows := redirectRows(t, out); len(rows) != 0 {
		t.Errorf("after the page went: %v", rows)
	}
}

func mustID(t *testing.T, s string) uint {
	t.Helper()
	var out uint
	if _, err := fmt.Sscanf(s, "%d", &out); err != nil {
		t.Fatalf("parsing id %q: %v", s, err)
	}
	return out
}
