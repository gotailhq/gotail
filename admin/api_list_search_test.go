package admin_test

import (
	"net/url"
	"testing"

	"github.com/gotailhq/gotail/core/media"
)

func searchTotal(t *testing.T, env *testEnv, list, query string) int {
	t.Helper()
	w, out := doJSON(t, env, "GET", "/admin/api/"+list+"q="+url.QueryEscape(query), env.admin, nil)
	if w.Code != 200 {
		t.Fatalf("%s %q: %d %v", list, query, w.Code, out)
	}
	return asInt(out["total"])
}

func TestListsIgnoreCaseInEveryAlphabet(t *testing.T) {
	env := newEnv(t)
	createPage(t, env, homePageID(t, env), "ПРИВІТ Über", "hello")
	for _, row := range []any{
		&media.Image{Title: "ПРИВІТ Über", File: "a.png"},
		&media.Document{Title: "ПРИВІТ Über", File: "a.pdf"},
		&author{Name: "ПРИВІТ Über"},
	} {
		if err := env.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, list := range []string{"pages?flat=true&", "media?", "documents?", "snippets/test_authors?"} {
		for _, query := range []string{"привіт", "über"} {
			if n := searchTotal(t, env, list, query); n != 1 {
				t.Errorf("%s: %q found %d, want 1", list, query, n)
			}
		}
	}
}
