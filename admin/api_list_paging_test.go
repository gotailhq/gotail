package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
)

// TestListSearchAndPaging covers the shared ?q / ?page / ?per_page / ?id
// params on the media, document, snippet and flat-page list endpoints.
func TestListSearchAndPaging(t *testing.T) {
	env := newEnv(t)

	// --- Media library: three images, newest first in listings.
	for _, name := range []string{"alpha.jpg", "beta.jpg", "gamma-2025.jpg"} {
		body, contentType := makeMultipart(name, makeJPEG(t, 8, 8))
		req := httptest.NewRequest("POST", "/admin/api/media/upload", body)
		req.Header.Set("Content-Type", contentType)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
		w := httptest.NewRecorder()
		env.server.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", name, w.Code, w.Body.String())
		}
	}

	// Unpaginated: full list, per_page echoes the count.
	w, out := doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("media list: %d %s", w.Code, w.Body.String())
	}
	imgs := out["images"].([]any)
	if len(imgs) != 3 || asInt(out["total"]) != 3 || asInt(out["per_page"]) != 3 {
		t.Fatalf("media unpaginated: %v", out)
	}

	// Case-insensitive title search.
	w, out = doJSON(t, env, "GET", "/admin/api/media?q=BETA", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "beta.jpg" {
		t.Fatalf("media search: %v", out)
	}

	// A literal % is not a wildcard (URL-encoded: q=a%25b arrives as "a%b").
	w, out = doJSON(t, env, "GET", "/admin/api/media?q=a%25b", env.admin, nil)
	if asInt(out["total"]) != 0 {
		t.Fatalf("media escaped search: %v", out)
	}

	// Pagination: newest first, so page 1 is [gamma, beta], page 2 [alpha].
	w, out = doJSON(t, env, "GET", "/admin/api/media?page=1&per_page=2", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 2 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "gamma-2025.jpg" {
		t.Fatalf("media page 1: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/media?page=2&per_page=2", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "alpha.jpg" || asInt(out["total"]) != 3 {
		t.Fatalf("media page 2: %v", out)
	}

	// A page beyond the end is empty but keeps the total.
	w, out = doJSON(t, env, "GET", "/admin/api/media?page=9&per_page=2", env.admin, nil)
	if len(out["images"].([]any)) != 0 || asInt(out["total"]) != 3 {
		t.Fatalf("media past end: %v", out)
	}

	// ?id returns a single item.
	w, out = doJSON(t, env, "GET", "/admin/api/media?id=1", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "alpha.jpg" || asInt(out["total"]) != 1 {
		t.Fatalf("media by id: %v", out)
	}

	// --- Documents: two files.
	for _, name := range []string{"annual-report.pdf", "meeting-notes.txt"} {
		data := []byte("%PDF-1.4 fake document bytes")
		if name == "meeting-notes.txt" {
			data = []byte("plain text notes")
		}
		body, contentType := makeMultipart(name, data)
		req := httptest.NewRequest("POST", "/admin/api/documents/upload", body)
		req.Header.Set("Content-Type", contentType)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
		w := httptest.NewRecorder()
		env.server.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", name, w.Code, w.Body.String())
		}
	}

	w, out = doJSON(t, env, "GET", "/admin/api/documents?q=REPORT", env.admin, nil)
	docs := out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents search: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/documents?page=2&per_page=1", env.admin, nil)
	docs = out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents page 2: %v", out) // newest first: [notes, report]
	}
	w, out = doJSON(t, env, "GET", "/admin/api/documents?id=1", env.admin, nil)
	docs = out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents by id: %v", out)
	}

	// --- Snippets: three authors (id ASC listing).
	for _, name := range []string{"Alice Adams", "Bob Brown", "Carol Clark"} {
		w, out = doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": name})
		if w.Code != http.StatusCreated {
			t.Fatalf("create author %s: %d %v", name, w.Code, out)
		}
	}

	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?q=bob", env.admin, nil)
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Bob Brown" {
		t.Fatalf("snippet search: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?page=2&per_page=2", env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Carol Clark" {
		t.Fatalf("snippet page 2: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?id=2", env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Bob Brown" {
		t.Fatalf("snippet by id: %v", out)
	}

	// --- Pages, flat listing (includes the hidden abstract root).
	var root page.BasePage
	if err := env.db.Where("path = ?", page.RootPath).First(&root).Error; err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Alpha page", "Beta page", "Gamma page"} {
		slug := strings.ToLower(strings.Fields(title)[0])
		w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin,
			map[string]string{"parent": strconv.FormatUint(uint64(root.ID), 10), "content_type": "test.TestPage", "title": title, "slug": slug})
		if w.Code != http.StatusCreated {
			t.Fatalf("create page %s: %d %v", title, w.Code, out)
		}
	}

	w, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true", env.admin, nil)
	if asInt(out["total"]) != 3 { // the three pages; the abstract root is not one
		t.Fatalf("pages flat: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true&q=BETA", env.admin, nil)
	prows := out["rows"].([]any)
	if len(prows) != 1 || fmt.Sprint(prows[0].(map[string]any)["title"]) != "Beta page" {
		t.Fatalf("pages search: %v", out)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true&page=2&per_page=2", env.admin, nil)
	prows = out["rows"].([]any)
	if len(prows) != 1 {
		t.Fatalf("pages page 2: %v", out)
	}
	var got []string
	for _, r := range prows {
		got = append(got, fmt.Sprint(r.(map[string]any)["title"]))
	}
	if got[0] != "Gamma page" {
		t.Fatalf("pages page 2 order: %v", got) // path ASC: alpha, beta | gamma
	}

	var gamma page.BasePage
	if err := env.db.Where("slug = ?", "gamma").First(&gamma).Error; err != nil {
		t.Fatal(err)
	}
	w, out = doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages?flat=true&id=%d", gamma.ID), env.admin, nil)
	prows = out["rows"].([]any)
	if len(prows) != 1 || fmt.Sprint(prows[0].(map[string]any)["title"]) != "Gamma page" {
		t.Fatalf("pages by id: %v", out)
	}
	// A single-page lookup carries the tree path, and so does the listing: the
	// move dialog needs it to leave a page's own subtree out.
	if got, _ := prows[0].(map[string]any)["path"].(string); got != string(gamma.Path) {
		t.Fatalf("pages by id path = %q, want %q", got, gamma.Path)
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true", env.admin, nil)
	if got, _ := out["rows"].([]any)[0].(map[string]any)["path"].(string); got == "" {
		t.Fatal("a flat listing should carry paths")
	}

	// exclude leaves out a page with everything below it, which is what a move
	// dialog needs for every page it is moving.
	alpha := page.BasePage{}
	if err := env.db.Where("slug = ?", "alpha").First(&alpha).Error; err != nil {
		t.Fatal(err)
	}
	under := mkChild(t, env, alpha.ID, "Alpha child", "alpha-child")
	beta := page.BasePage{}
	if err := env.db.Where("slug = ?", "beta").First(&beta).Error; err != nil {
		t.Fatal(err)
	}
	w, out = doJSON(t, env, "GET",
		fmt.Sprintf("/admin/api/pages?flat=true&exclude=%d,%d", alpha.ID, beta.ID), env.admin, nil)
	for _, r := range out["rows"].([]any) {
		id := uint(r.(map[string]any)["id"].(float64))
		if id == alpha.ID || id == under {
			t.Fatalf("exclude should leave out %d and its child", alpha.ID)
		}
		if id == beta.ID {
			t.Fatalf("exclude should leave out the other page being moved (%d)", beta.ID)
		}
	}
}

// mkChild creates a child page and returns its id.
func mkChild(t *testing.T, env *testEnv, parent uint, title, slug string) uint {
	t.Helper()
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin,
		map[string]string{"parent": strconv.FormatUint(uint64(parent), 10), "content_type": "test.TestPage", "title": title, "slug": slug})
	if w.Code != http.StatusCreated {
		t.Fatalf("create %s: %d %v", title, w.Code, out)
	}
	return uint(out["id"].(float64))
}

func asInt(v any) int {
	f, ok := v.(float64)
	if !ok {
		return -1
	}
	return int(f)
}
