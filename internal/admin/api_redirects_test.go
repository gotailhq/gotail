package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
)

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

// createTestSite makes a site whose root is a published Home page.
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
		map[string]string{"hostname": "example.com", "root_page": homeID, "is_default_site": "1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create site: %d %v", w.Code, out)
	}
	return strconv.FormatFloat(out["id"].(float64), 'f', -1, 64), homeID
}

func TestRedirectsAPI(t *testing.T) {
	env := newEnv(t)
	siteID, homeID := createTestSite(t, env)

	// A page has a public URL only inside the tree of a site.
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

	w, out = doJSON(t, env, "GET", "/admin/api/redirects/new?path=%2Fabout-us", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new form: %d %s", w.Code, w.Body.String())
	}
	if got := fieldByName(t, out, "old_path")["value"]; fmt.Sprint(got) != "/about-us" {
		t.Errorf("old_path prefill = %v, want /about-us", got)
	}
	pageField := fieldByName(t, out, "page")
	if fmt.Sprint(pageField["kind"]) != "page" {
		t.Errorf("the page field kind = %v, want page", pageField["kind"])
	}
	if opts, _ := pageField["options"].([]any); len(opts) != 0 {
		t.Errorf("the chooser carries %d options", len(opts))
	}

	w, out = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/about-us", "page": pageID, "url": "", "temporary": "false"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create redirect: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(int(out["id"].(float64)))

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

	// The chooser holds the page id, so saving without touching it keeps the page.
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

	// The path cannot change, even when the body names another.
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

	w, _ = doJSON(t, env, "DELETE", "/admin/api/redirects/"+id, env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	if rows := redirectRows(t, out); len(rows) != 0 {
		t.Errorf("after delete: %v", rows)
	}

	// An editor holds neither settings:view nor settings:edit.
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

func TestRedirectsListReadsItsPagesAtOnce(t *testing.T) {
	env := newEnv(t)
	site, home := createTestSite(t, env)
	siteID, _ := strconv.Atoi(site)
	homeID, _ := strconv.Atoi(home)
	pageID := uint(homeID)
	for i := range 20 {
		rd := redirect.Redirect{SiteID: uint(siteID), OldPath: fmt.Sprintf("/old-%d", i), PageID: &pageID}
		if err := env.db.Create(&rd).Error; err != nil {
			t.Fatal(err)
		}
	}
	reads := 0
	count := func(tx *gorm.DB) {
		if tx.Statement.Table == (page.BasePage{}).TableName() {
			reads++
		}
	}
	if err := env.db.Callback().Query().After("gorm:query").Register("count", count); err != nil {
		t.Fatal(err)
	}
	_, out := doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	rows := redirectRows(t, out)
	if len(rows) != 20 || rows[19]["to"] != "Home" || rows[19]["to_url"] != "/" {
		t.Errorf("redirects = %v", rows)
	}
	if reads > 2 {
		t.Errorf("the pages were read %d times: once is for the redirects and once for the sites", reads)
	}
}

func TestRedirectsOfADeletedSiteStayInTheList(t *testing.T) {
	env := newEnv(t)
	_, home := createTestSite(t, env)
	sea := page.Site{Hostname: "sea.test", Port: 80, RootPageID: mustID(t, home)}
	if err := env.db.Create(&sea).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&redirect.Redirect{SiteID: sea.ID, OldPath: "/old", URL: "/new"}).Error; err != nil {
		t.Fatal(err)
	}
	if w := doRaw(t, env, "DELETE", fmt.Sprintf("/admin/api/sites/%d", sea.ID), env.admin); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	_, out := doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil)
	if rows := redirectRows(t, out); len(rows) != 1 || rows[0]["old_path"] != "/old" || rows[0]["hostname"] != nil {
		t.Errorf("the list has %v", rows)
	}
}

func TestRedirectsCleanedUpOnPageDelete(t *testing.T) {
	env := newEnv(t)
	siteID, homeID := createTestSite(t, env)

	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": homeID, "content_type": "test.TestPage", "title": "Doomed", "slug": "doomed"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	pageID := mustID(t, fmt.Sprint(int(out["id"].(float64))))

	// Only a published page can be a destination.
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages/"+fmt.Sprint(pageID)+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish: %d", w.Code)
	}
	w, _ = doJSON(t, env, "POST", "/admin/api/redirects", env.admin,
		map[string]string{"site": siteID, "old_path": "/doomed-old", "page": fmt.Sprint(pageID)})
	if w.Code != http.StatusCreated {
		t.Fatalf("create redirect: %d %s", w.Code, w.Body.String())
	}

	if w, _ := doJSON(t, env, "DELETE", "/admin/api/pages/"+fmt.Sprint(pageID), env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("delete page: %d", w.Code)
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

// The body is built from the form, the way the admin does it.
func TestTemporaryRedirectCheckbox(t *testing.T) {
	env := newEnv(t)
	createTestSite(t, env)
	_, out := doJSON(t, env, "GET", "/admin/api/redirects/new?path=/sale", env.admin, nil)
	vals := formValues(out)
	vals["url"] = "https://example.com/"
	for name := range vals {
		if f := fieldByName(t, out, name); f["label"] == "Temporary redirect" {
			vals[name] = "1"
		}
	}
	w, out := doJSON(t, env, "POST", "/admin/api/redirects", env.admin, vals)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var stored redirect.Redirect
	if err := env.db.First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if !stored.Temporary {
		t.Error("the ticked checkbox stored a permanent redirect")
	}
}
