package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/internal/instead"
)

func TestListSearchAndPaging(t *testing.T) {
	env := newEnv(t)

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

	// Without paging, per_page is the total.
	w, out := doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("media list: %d %s", w.Code, w.Body.String())
	}
	imgs := out["images"].([]any)
	if len(imgs) != 3 || asInt(out["total"]) != 3 || asInt(out["per_page"]) != 3 {
		t.Fatalf("media unpaginated: %v", out)
	}

	_, out = doJSON(t, env, "GET", "/admin/api/media?q=BETA", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "beta.jpg" {
		t.Fatalf("media search: %v", out)
	}

	// A literal % is not a wildcard (URL-encoded: q=a%25b arrives as "a%b").
	_, out = doJSON(t, env, "GET", "/admin/api/media?q=a%25b", env.admin, nil)
	if asInt(out["total"]) != 0 {
		t.Fatalf("media escaped search: %v", out)
	}

	// Pagination: newest first, so page 1 is [gamma, beta], page 2 [alpha].
	_, out = doJSON(t, env, "GET", "/admin/api/media?page=1&per_page=2", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 2 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "gamma-2025.jpg" {
		t.Fatalf("media page 1: %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/media?page=2&per_page=2", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "alpha.jpg" || asInt(out["total"]) != 3 {
		t.Fatalf("media page 2: %v", out)
	}

	_, out = doJSON(t, env, "GET", "/admin/api/media?page=9&per_page=2", env.admin, nil)
	if len(out["images"].([]any)) != 0 || asInt(out["total"]) != 3 {
		t.Fatalf("media past end: %v", out)
	}

	_, out = doJSON(t, env, "GET", "/admin/api/media?ids=1", env.admin, nil)
	imgs = out["images"].([]any)
	if len(imgs) != 1 || fmt.Sprint(imgs[0].(map[string]any)["title"]) != "alpha.jpg" || asInt(out["total"]) != 1 {
		t.Fatalf("media by id: %v", out)
	}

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

	_, out = doJSON(t, env, "GET", "/admin/api/documents?q=REPORT", env.admin, nil)
	docs := out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents search: %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/documents?page=2&per_page=1", env.admin, nil)
	docs = out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents page 2: %v", out) // newest first: [notes, report]
	}
	_, out = doJSON(t, env, "GET", "/admin/api/documents?ids=1", env.admin, nil)
	docs = out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents by id: %v", out)
	}

	for _, name := range []string{"Alice Adams", "Bob Brown", "Carol Clark"} {
		w, out = doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": name})
		if w.Code != http.StatusCreated {
			t.Fatalf("create author %s: %d %v", name, w.Code, out)
		}
	}

	_, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?q=bob", env.admin, nil)
	rows := out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Bob Brown" {
		t.Fatalf("snippet search: %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?page=2&per_page=2", env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Carol Clark" {
		t.Fatalf("snippet page 2: %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/snippets/test_authors?ids=2", env.admin, nil)
	rows = out["rows"].([]any)
	if len(rows) != 1 || fmt.Sprint(rows[0].(map[string]any)["cells"].([]any)[0]) != "Bob Brown" {
		t.Fatalf("snippet by id: %v", out)
	}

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

	_, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true", env.admin, nil)
	if asInt(out["total"]) != 3 { // the three pages; the abstract root is not one
		t.Fatalf("pages flat: %v", out)
	}
	_, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true&q=BETA", env.admin, nil)
	prows := out["rows"].([]any)
	if len(prows) != 1 || fmt.Sprint(prows[0].(map[string]any)["title"]) != "Beta page" {
		t.Fatalf("pages search: %v", out)
	}
	if err := instead.Own(env.db).Model(&page.BasePage{}).Where("slug = ?", "beta").
		Updates(map[string]any{"live": true, "has_unpublished_changes": true}).Error; err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "?flat=true"} { // the tree and the search show the same state
		_, out = doJSON(t, env, "GET", "/admin/api/pages"+query, env.admin, nil)
		for _, row := range out["rows"].([]any) {
			r := row.(map[string]any)
			if changed := r["has_unpublished_changes"] == true; changed != (r["title"] == "Beta page") {
				t.Errorf("pages%s: %v has_unpublished_changes = %v", query, r["title"], changed)
			}
		}
	}
	_, out = doJSON(t, env, "GET", "/admin/api/pages?flat=true&page=2&per_page=2", env.admin, nil)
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
	_, out = doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages?flat=true&ids=%d", gamma.ID), env.admin, nil)
	prows = out["rows"].([]any)
	if len(prows) != 1 || fmt.Sprint(prows[0].(map[string]any)["title"]) != "Gamma page" {
		t.Fatalf("pages by id: %v", out)
	}

	// exclude leaves out a page and everything below it.
	alpha := page.BasePage{}
	if err := env.db.Where("slug = ?", "alpha").First(&alpha).Error; err != nil {
		t.Fatal(err)
	}
	under := mkChild(t, env, alpha.ID, "Alpha child", "alpha-child")
	beta := page.BasePage{}
	if err := env.db.Where("slug = ?", "beta").First(&beta).Error; err != nil {
		t.Fatal(err)
	}
	_, out = doJSON(t, env, "GET",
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

func TestWhatOneCanLookForInTheListOfPages(t *testing.T) {
	env := newEnv(t)
	home := fmt.Sprint(homePageID(t, env))
	add := func(parent, slug string) string {
		t.Helper()
		out := ask(t, env, "POST", "/admin/api/pages", map[string]string{"parent": parent, "content_type": "test.TestPage", "title": slug, "slug": slug})
		return fmt.Sprint(out["id"])
	}
	news := add(home, "news")
	online, changed, planned, waiting := add(news, "online"), add(news, "changed"), add(news, "planned"), add(news, "waiting")
	elsewhere := add(home, "elsewhere")
	path := func(id string) string { return "/admin/api/pages/" + id }
	env.server.JobsRunSince(time.Now())
	for _, id := range []string{news, online, changed, elsewhere} {
		ask(t, env, "POST", path(id)+"/publish", nil)
	}
	for _, id := range []string{planned, waiting} {
		ask(t, env, "POST", path(id)+"/submit", map[string]string{"note": "Please"})
	}
	ask(t, env, "POST", path(planned)+"/schedule", map[string]string{"at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	ask(t, env, "PUT", path(changed), map[string]string{"title": "changed", "slug": "changed", "body": "New"})

	look := func(query string) string {
		t.Helper()
		_, out := doJSON(t, env, "GET", "/admin/api/pages?"+query, env.admin, nil)
		var titles []string
		for _, r := range out["rows"].([]any) {
			row := r.(map[string]any)
			titles = append(titles, row["title"].(string))
			if last, _ := row["changed"].(map[string]any); last["by"] != "Admin User" || last["own"] != true || last["at"] == "" {
				t.Errorf("%s was changed by %v", row["title"], last)
			}
		}
		if out["total"] != float64(len(titles)) {
			t.Errorf("%s: %v pages in all, and %d are shown", query, out["total"], len(titles))
		}
		return strings.Join(titles, " ")
	}
	for query, want := range map[string]string{
		"parent_id=" + news:                       "online changed planned waiting",
		"parent_id=" + news + "&show=changed":     "changed waiting planned online",
		"parent_id=" + news + "&show=drafts":      "changed waiting planned",
		"parent_id=" + news + "&show=waiting":     "waiting",
		"parent_id=" + news + "&show=planned":     "planned",
		"parent_id=" + home + "&show=waiting":     "waiting",
		"show=planned":                            "planned",
		"flat=true&q=elsewhere&show=changed":      "elsewhere",
		"flat=true&q=elsewhere&show=drafts":       "",
		"parent_id=" + elsewhere + "&show=drafts": "",
	} {
		if got := look(query); got != want {
			t.Errorf("%s shows %q, want %q", query, got, want)
		}
	}
}
