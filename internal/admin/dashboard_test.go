package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/rbac"
	"gotail.org/core/versioning"
	"gotail.org/internal/update"
)

func TestDashboardCountsLivePages(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	createPage(t, env, home, "Draft", "draft")
	bulk(t, env, env.admin, "publish", []uint{home}, nil)
	if _, out := doJSON(t, env, "GET", "/admin/api/dashboard", env.admin, nil); out["live_pages"] != 1.0 {
		t.Errorf("live pages: %v, want 1", out["live_pages"])
	}
}

func TestDashboardListsThePagesEditedLast(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	var ids []uint
	for i := range 7 {
		ids = append(ids, createPage(t, env, home, fmt.Sprint("Page ", i), fmt.Sprint("page-", i)))
	}
	for range 3 {
		if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/pages/%d", ids[0]), env.editor, map[string]string{"title": "Page 0", "slug": "page-0"}); w.Code != http.StatusOK {
			t.Fatalf("saving: %d %v", w.Code, out)
		}
	}
	bulk(t, env, env.admin, "delete", []uint{ids[5]}, nil)
	var last versioning.Revision
	if err := env.db.Where("object_id = ?", ids[0]).Order("id DESC").First(&last).Error; err != nil {
		t.Fatal(err)
	}
	often := make([]versioning.Revision, 500) // somebody presses Ctrl+S after every word
	for i := range often {
		often[i], often[i].ID = last, 0
	}
	for i := range 2_500 { // and a large section went to the trash bin
		deleted := last
		deleted.ID, deleted.ObjectID = 0, uint(10_000+i)
		often = append(often, deleted)
	}
	if err := env.db.CreateInBatches(often, 500).Error; err != nil {
		t.Fatal(err)
	}
	_, out := doJSON(t, env, "GET", "/admin/api/dashboard", env.admin, nil)
	var got []string
	for _, r := range out["edited"].([]any) {
		row := r.(map[string]any)
		got = append(got, fmt.Sprint(row["title"], " by ", row["edited_by"]))
		if row["edited_at"] == "" || row["type_label"] != "Test page" {
			t.Errorf("a page edited last: %v", row)
		}
	}
	if want := "Page 0 by Ed Itor, Page 6 by Admin User, Page 4 by Admin User, Page 3 by Admin User, Page 2 by Admin User"; strings.Join(got, ", ") != want {
		t.Errorf("edited last: %s", strings.Join(got, ", "))
	}
}

func TestSnippetTypesAreCounted(t *testing.T) {
	env := newEnv(t)
	for _, name := range []string{"Jane", "Joan"} {
		doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": name})
	}
	for query, want := range map[string]any{"": nil, "?counts=true": 2.0} {
		_, out := doJSON(t, env, "GET", "/admin/api/snippet-types"+query, env.admin, nil)
		for _, e := range out["types"].([]any) {
			if entry := e.(map[string]any); entry["table"] == "test_authors" && entry["count"] != want {
				t.Errorf("snippet types%s: %v entries, want %v", query, entry["count"], want)
			}
		}
	}
}

func TestDashboardShowsOnlyWhatTheAccountMaySee(t *testing.T) {
	env := newEnv(t)
	for name, c := range map[string]struct {
		perms []rbac.Perm
		want  []string
	}{
		"admin access only": {nil, nil},
		"pages":             {[]rbac.Perm{rbac.PermPageView}, []string{"live_pages", "edited", "scheduled"}},
		"media":             {[]rbac.Perm{rbac.PermMediaView}, []string{"images", "documents"}},
	} {
		setGroup(t, env, "editor@test.dev", append(c.perms, rbac.PermAdminAccess)...)
		w, out := doJSON(t, env, "GET", "/admin/api/dashboard", env.editor, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", name, w.Code, out)
		}
		for _, key := range c.want {
			if out[key] == nil {
				t.Errorf("%s: %q is missing", name, key)
			}
			delete(out, key)
		}
		if len(out) != 0 {
			t.Errorf("%s: also sees %v", name, out)
		}
	}
}

func TestOnlySuperusersHearOfANewerGoTail(t *testing.T) {
	env := newEnv(t)
	boss := addAccount(t, env, "boss@test.dev", rbac.RoleAdmin)
	of := func(session string) any {
		_, out := doJSON(t, env, "GET", "/admin/api/dashboard", session, nil)
		return out["update"]
	}
	if got := of(env.admin); got != nil {
		t.Errorf("nobody has looked for a newer version, and there is %v", got)
	}
	env.server.Version, env.server.Updates = "0.1.0", update.Found("0.2.0")
	if got := fmt.Sprint(of(env.admin)); got != "map[running:0.1.0 version:0.2.0]" {
		t.Errorf("a superuser hears of %s", got)
	}
	if got := of(boss); got != nil {
		t.Errorf("somebody who cannot update GoTail hears of %v", got)
	}
	// Whoever may open the settings sees which one is running.
	for session, want := range map[string]any{env.admin: "0.1.0", boss: "0.1.0", env.editor: nil} {
		if _, out := doJSON(t, env, "GET", "/admin/api/settings", session, nil); out["version"] != want {
			t.Errorf("the settings say version %v, want %v", out["version"], want)
		}
	}
}
