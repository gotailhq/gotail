package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
)

// SQLite ignores the length of a column, PostgreSQL refuses what does not fit.
func TestLongTexts(t *testing.T) {
	env := newEnv(t)
	long := strings.Repeat("ж", 3000)
	homeID := homePageID(t, env)
	home, page := fmt.Sprint(homeID), fmt.Sprint(createPage(t, env, homeID, "Short", "short"))
	img, doc := media.Image{Title: "a", File: "a.png"}, media.Document{Title: "a", File: "a.pdf"}
	env.db.Create(&img)
	env.db.Create(&doc)
	const tooLong = "at most"
	for _, c := range []struct {
		method, path string
		values       map[string]string
		status       int
		says         string
	}{
		{"PUT", "pages/" + page, map[string]string{"title": long, "meta_title": long, "og_title": long, "canonical_url": "https://example.com/" + long}, 200, ""},
		{"PUT", "pages/" + page, map[string]string{"slug": strings.Repeat("a", 256)}, 400, tooLong},
		{"POST", "pages", map[string]string{"content_type": "test.TestPage", "parent": home, "title": "x", "slug": strings.Repeat("a", 5000)}, 400, tooLong},
		{"PUT", fmt.Sprintf("media/%d", img.ID), map[string]string{"title": long, "alt_text": long}, 200, ""},
		{"PUT", fmt.Sprintf("documents/%d", doc.ID), map[string]string{"title": long}, 200, ""},
		{"POST", "snippets/test_authors", map[string]string{"name": strings.Repeat("ж", 100)}, 201, ""},
		{"POST", "snippets/test_authors", map[string]string{"name": strings.Repeat("ж", 101)}, 400, "Full name must be at most 100 characters."},
		{"POST", "users", map[string]string{"email": "long@example.com", "password": "long enough", "first_name": long, "last_name": long}, 201, ""},
		{"POST", "users", map[string]string{"email": long + "@example.com", "password": "long enough"}, 400, "email address"},
		{"POST", "users", map[string]string{"email": "nobody", "password": "long enough"}, 400, "email address"},
		{"POST", "roles", map[string]string{"name": "long", "display_name": long, "description": long}, 201, ""},
		{"POST", "sites", map[string]string{"hostname": strings.Repeat("a", 300) + ".com", "root_page": home}, 400, "ostname"},
		{"POST", "sites", map[string]string{"hostname": "example.com", "site_name": long, "root_page": home}, 201, ""},
		{"POST", "redirects", map[string]string{"site": "1", "old_path": "/" + long, "url": "/"}, 400, "too long"},
		{"POST", "redirects", map[string]string{"site": "1", "old_path": "/old", "url": "/" + long}, 201, ""},
	} {
		w, out := doJSON(t, env, c.method, "/admin/api/"+c.path, env.admin, c.values)
		if w.Code != c.status || !strings.Contains(fmt.Sprint(out["error"]), c.says) {
			t.Errorf("%s %s %.40v: %d %.200s, want %d %q", c.method, c.path, c.values, w.Code, w.Body, c.status, c.says)
		}
	}
	for _, name := range []string{long + ".png", strings.Repeat("a", 3000) + ".png"} {
		if w := uploadStatus(t, env, "/admin/api/media/upload", name, makePNG(t, 4, 4)); w.Code != http.StatusCreated {
			t.Errorf("an upload with a long name: %d %.200s", w.Code, w.Body)
		}
	}
	if w := uploadStatus(t, env, "/admin/api/documents/upload", long+".txt", []byte("text")); w.Code != http.StatusCreated {
		t.Errorf("a document with a long name: %d %.200s", w.Code, w.Body)
	}
}
