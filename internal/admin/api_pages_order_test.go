package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"gotail.org/core/rbac"
)

// orderOf lists the titles of a level, as the page list shows them.
func orderOf(t *testing.T, env *testEnv, parent uint) string {
	t.Helper()
	var titles []string
	for _, row := range ask(t, env, "GET", fmt.Sprintf("/admin/api/pages?parent_id=%d", parent), nil)["rows"].([]any) {
		titles = append(titles, fmt.Sprint(row.(map[string]any)["title"]))
	}
	return strings.Join(titles, " ")
}

func TestPagesGetAnOrderOfTheirOwn(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	ids := map[string]uint{}
	for _, title := range []string{"A", "B", "C", "D"} {
		ids[title] = createPage(t, env, home, title, strings.ToLower(title))
	}
	ids["Below"] = createPage(t, env, ids["A"], "Below", "below")
	for _, title := range []string{"A", "C"} { // an editor may also move what is published
		ask(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/publish", ids[title]), nil)
	}
	put := func(session, title string, body any) (int, string) {
		t.Helper()
		w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/pages/%d/position", ids[title]), session, body)
		return w.Code, fmt.Sprint(out["error"])
	}
	for _, step := range []struct {
		title string
		index int
		want  string
	}{{"D", 0, "D A B C"}, {"D", 2, "A B D C"}, {"A", 99, "B D C A"}, {"A", 3, "B D C A"}, {"C", -5, "C B D A"}} {
		if code, problem := put(env.editor, step.title, map[string]int{"index": step.index}); code != http.StatusNoContent {
			t.Fatalf("%s to %d: %d %s", step.title, step.index, code, problem)
		}
		if got := orderOf(t, env, home); got != step.want {
			t.Errorf("%s to %d: %s, want %s", step.title, step.index, got, step.want)
		}
	}
	if got := orderOf(t, env, ids["A"]); got != "Below" {
		t.Errorf("below A there is %s", got)
	}

	// The place is that of a list from before, and the page goes where it was put in there.
	for _, step := range []struct {
		title, after string
		index        int
		want         string
	}{{"C", "D", 1, "B D C A"}, {"B", "A", 0, "D C A B"}, {"A", "Below", 0, "A D C B"}, {"D", "D", 3, "A C B D"}} {
		if code, problem := put(env.editor, step.title, map[string]uint{"index": uint(step.index), "after": ids[step.after]}); code != http.StatusNoContent {
			t.Fatalf("%s after %s: %d %s", step.title, step.after, code, problem)
		}
		if got := orderOf(t, env, home); got != step.want {
			t.Errorf("%s after %s: %s, want %s", step.title, step.after, got, step.want)
		}
	}

	if code, problem := put(env.admin, "A", map[string]string{}); code != http.StatusBadRequest || !strings.Contains(problem, "index") {
		t.Errorf("without an index: %d %s", code, problem)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageEdit)
	if code, _ := put(env.editor, "A", map[string]int{"index": 0}); code != http.StatusForbidden {
		t.Errorf("without page:move: %d", code)
	}
	ids["none"] = ids["Below"] + 100
	if code, _ := put(env.admin, "none", map[string]int{"index": 0}); code != http.StatusNotFound {
		t.Errorf("a page that is gone: %d", code)
	}
	if got := orderOf(t, env, home); got != "A C B D" {
		t.Errorf("a refused request has changed the order to %s", got)
	}
	entries := ask(t, env, "GET", "/admin/api/audit?per_page=100&action=page.reorder", nil)["rows"].([]any)
	if last := entries[len(entries)-1].(map[string]any); last["summary"] != "Reordered page “D”" || last["user"] != "editor@test.dev" {
		t.Errorf("the audit log has %v", last)
	}
}

func TestTwoPeopleWhoReorderAtOnceLeaveOneOrder(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	var paths []string
	for i := range 6 {
		paths = append(paths, fmt.Sprintf("/admin/api/pages/%d/position", createPage(t, env, home, fmt.Sprint("P", i), fmt.Sprint("p", i))))
	}
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() {
			if w, out := doJSON(t, env, "PUT", path, []string{env.admin, env.editor}[i%2], map[string]int{"index": 5 - i}); w.Code != http.StatusNoContent {
				t.Errorf("%s: %d %v", path, w.Code, out)
			}
		})
	}
	wg.Wait()
	var places []int
	if err := env.db.Table("gotail_pages").Where("path LIKE ?", "%.p_").Order("sort_order").Pluck("sort_order", &places).Error; err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(places) != "[0 1 2 3 4 5]" {
		t.Errorf("the places are %v", places)
	}
}
