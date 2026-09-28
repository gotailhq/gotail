package admin_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// TestCreatePageAtTopLevel covers the picker's "Top level": the parent of a page
// created outside every other page is the tree's root, which no listing offers as
// a row, so the field says it accepts it (allow_root) and 0 is what the chooser
// sends.
func TestCreatePageAtTopLevel(t *testing.T) {
	env := newEnv(t)

	w, out := doJSON(t, env, "GET", "/admin/api/pages/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("new page form: %d %s", w.Code, w.Body.String())
	}
	if root, _ := fieldByName(t, out, "parent")["allow_root"].(bool); !root {
		t.Error("the parent field does not offer the top level")
	}

	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": "0", "content_type": testPageType, "title": "Loose", "slug": "loose",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create at the top level: %d %s", w.Code, w.Body.String())
	}
	var p page.BasePage
	if err := env.db.First(&p, uint(out["id"].(float64))).Error; err != nil {
		t.Fatal(err)
	}
	if string(p.Path) != "root.loose" || p.Depth != 1 {
		t.Errorf("path = %q depth = %d, want root.loose at depth 1", p.Path, p.Depth)
	}
}

// TestPageLevelHidesMovedSubtrees covers the destination picker of a move: the
// pages being moved are left out of the level being browsed, with everything
// below them, so nowhere invalid can be reached or picked.
func TestPageLevelHidesMovedSubtrees(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	kid := createPage(t, env, home, "Kid", "kid")
	createPage(t, env, kid, "Grand", "grand")
	createPage(t, env, home, "Other", "other")

	titles := func(out map[string]any) []string {
		t.Helper()
		rows, _ := out["rows"].([]any)
		got := make([]string, 0, len(rows))
		for _, r := range rows {
			row, _ := r.(map[string]any)
			got = append(got, row["title"].(string))
		}
		return got
	}

	// Inside home: the kid and its subtree are gone, and the other page stays.
	w, out := doJSON(t, env, "GET",
		"/admin/api/pages?parent_id="+strconv.FormatUint(uint64(home), 10)+"&exclude="+strconv.FormatUint(uint64(kid), 10),
		env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("level: %d %s", w.Code, w.Body.String())
	}
	got := titles(out)
	if len(got) != 1 || got[0] != "Other" {
		t.Errorf("level with a subtree excluded = %v, want [Other]", got)
	}

	// At the top level: home is out, so the whole subtree is out.
	w, out = doJSON(t, env, "GET", "/admin/api/pages?exclude="+strconv.FormatUint(uint64(home), 10), env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("top level: %d %s", w.Code, w.Body.String())
	}
	for _, title := range titles(out) {
		if title == "Home" {
			t.Errorf("a page being moved is still offered at the top level: %v", titles(out))
		}
	}
}
