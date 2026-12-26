package admin_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestRefusalsAreWrittenForEditors(t *testing.T) {
	env := newEnv(t)
	site, home := createTestSite(t, env)
	redirectTo := func(old, url, page string) map[string]string {
		return map[string]string{"site": site, "old_path": old, "url": url, "page": page}
	}
	doJSON(t, env, "POST", "/admin/api/redirects", env.admin, redirectTo("/taken", "/x", ""))

	for _, tc := range []struct {
		path   string
		body   map[string]string
		status int
		want   string
	}{
		{"redirects", redirectTo("/a", "/x", home), 400, "Choose a page or enter a URL, not both."},
		{"redirects", redirectTo("/a", "", ""), 400, "Choose the page or enter the URL to send visitors to."},
		{"redirects", redirectTo("/a", "junk", ""), 400, "“junk” is not a URL such as https://example.com/news or a path such as /news."},
		{"redirects", redirectTo("/taken", "/y", ""), 409, "This path already has a redirect."},
		{"redirects", redirectTo("/a", "", "999"), 404, "This no longer exists: it may have been deleted in the meantime."},
		{"pages/999/publish", nil, 404, "This page no longer exists."},
		{"sites", map[string]string{"hostname": "example.com", "root_page": home}, 409, "Another site already uses the hostname example.com."},
		{"pages", map[string]string{"parent": home, "content_type": "no.Such", "title": "A", "slug": "a"}, 400, "Unknown page type."},
		{"pages", map[string]string{"parent": home, "content_type": testPageType, "title": "A", "slug": "A b"}, 400, "A slug may have only lowercase letters, digits, hyphens and underscores."},
	} {
		w, out := doJSON(t, env, "POST", "/admin/api/"+tc.path, env.admin, tc.body)
		if w.Code != tc.status || out["error"] != tc.want {
			t.Errorf("%s %v: %d %q, want %d %q", tc.path, tc.body, w.Code, out["error"], tc.status, tc.want)
		}
	}

	id := mustID(t, home)
	if _, results, _ := bulk(t, env, env.admin, "move", []uint{id}, map[string]any{"parent": id}); results[0].Error != "A page cannot be moved under itself." {
		t.Errorf("moving a page under itself: %q", results[0].Error)
	}
}

func TestServerFailuresGoToTheLog(t *testing.T) {
	env := newEnv(t)
	var log bytes.Buffer
	env.server.Logger = slog.New(slog.NewTextHandler(&log, nil))
	if err := env.db.Migrator().DropTable("test_authors"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/admin/api/snippets/test_authors"},
		{"POST", "/admin/api/snippets/test_authors"},
	} {
		log.Reset()
		w, out := doJSON(t, env, tc.method, tc.path, env.admin, map[string]string{"name": "Ada"})
		if w.Code != http.StatusInternalServerError || !strings.HasPrefix(fmt.Sprint(out["error"]), "Something went wrong") {
			t.Errorf("%s: %d %v", tc.method, w.Code, out)
		}
		if !strings.Contains(log.String(), tc.path) || !strings.Contains(log.String(), "test_authors") {
			t.Errorf("%s: the log says %q", tc.method, log.String())
		}
	}
}
