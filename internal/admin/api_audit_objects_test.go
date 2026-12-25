package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"gotail.org/core/rbac"
	"gotail.org/internal/admin"
)

func TestAuditEntriesNameTheirObject(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	ids := map[string]uint{}
	send := func(method, path string, body any, want string, args ...any) {
		t.Helper()
		w, out := doJSON(t, env, method, "/admin/api/"+path, env.admin, body)
		if id, ok := out["id"].(float64); ok {
			ids[path] = uint(id)
		}
		rows, _ := auditRows(t, env, env.admin, "per_page=1")
		got := fmt.Sprintf("%v %v #%v: %v", rows[0]["action"], rows[0]["object_type"], rows[0]["object_id"], rows[0]["summary"])
		if want := fmt.Sprintf(want, args...); got != want {
			t.Errorf("%s %s (%d) is logged as\n  %s, want\n  %s", method, path, w.Code, got, want)
		}
	}
	form := func(kv ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}

	about := createPage(t, env, home, "About", "about")
	send("PUT", fmt.Sprintf("pages/%d", about), form("title", "About", "slug", "about"), "page.update page #%d: Changed page “About”", about)
	send("POST", fmt.Sprintf("pages/%d/publish", about), nil, "page.publish page #%d: Published page “About”", about)
	send("PUT", fmt.Sprintf("pages/%d", about), form("title", "About", "slug", "No good"), "page.update page #%d: Could not update page “About”", about)
	send("DELETE", fmt.Sprintf("pages/%d", about), nil, "page.delete page #%d: Deleted page “About”", about)
	send("POST", "pages", form("parent", fmt.Sprint(home), "content_type", "test.TestPage", "title", "Q&A", "slug", "qa"),
		"page.create page #%d: Created page “Q&A”", about+1)

	send("POST", "snippets/test_authors", form("name", "Ada"), "snippet.create snippet #1: Created snippet “Authors: Ada”")
	send("PUT", "snippets/test_authors/1", form("name", "Ada L."), "snippet.update snippet #1: Changed snippet “Authors: Ada”")
	send("DELETE", "snippets/test_authors/1", nil, "snippet.delete snippet #1: Deleted snippet “Authors: Ada L.”")

	send("POST", "roles", map[string]any{"name": "press", "display_name": "Press"}, "group.create group #<nil>: Created group “Press”")
	send("DELETE", "roles/press", nil, "group.delete group #<nil>: Deleted group “Press”")
	send("POST", "users", form("email", "ann@test.dev", "password", "pw-ann-123", "role", rbac.RoleViewer, "is_active", "1"),
		"user.create user #3: Created account “ann@test.dev”")
	send("DELETE", "users/3", nil, "user.delete user #3: Deleted account “ann@test.dev”")

	send("POST", "sites", map[string]any{"hostname": "b.test", "root_page": fmt.Sprint(home)}, "site.create site #1: Created site “b.test”")
	send("POST", "redirects", form("site", "1", "old_path", "/old", "url", "/new"), "redirect.create redirect #1: Created redirect “/old”")
	send("DELETE", "redirects/1", nil, "redirect.delete redirect #1: Deleted redirect “/old”")
	send("DELETE", "sites/1", nil, "site.delete site #1: Could not delete site “b.test”")
	send("POST", "sites", map[string]any{"hostname": "c.test", "root_page": fmt.Sprint(home)}, "site.create site #2: Created site “c.test”")
	send("DELETE", "sites/2", nil, "site.delete site #2: Deleted site “c.test”")
}

func TestAuditNamesEveryPageOfABulkAction(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	one, two := createPage(t, env, home, "One", "one"), createPage(t, env, home, "Two", "two")
	bulk(t, env, env.admin, "publish", []uint{one, two, 9999}, nil)
	rows, total := auditRows(t, env, env.admin, "action=page.publish")
	if total != 3 {
		t.Fatalf("%d entries for three pages: %v", total, rows)
	}
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("#%v %v %v", r["object_id"], r["failed"], r["summary"]))
	}
	want := fmt.Sprintf("#9999 true Could not publish page\n#%d false Published page “Two”\n#%d false Published page “One”", two, one)
	if strings.Join(got, "\n") != want {
		t.Errorf("logged\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}

func TestAuditNamesTheExtension(t *testing.T) {
	env := newEnv(t)
	env.server.HandleExtension("charts", rbac.PermPageView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admin.Audit(r, "Sent \"Sales\" to\x01 Ann", "to", "ann@test.dev")
	}))
	for method, action := range map[string]string{"POST": "ext.charts.create", "PUT": "ext.charts.update", "DELETE": "ext.charts.delete"} {
		doRaw(t, env, method, "/admin/api/ext/charts/sales", env.admin)
		rows, total := auditRows(t, env, env.admin, "action="+action)
		if total != 1 {
			t.Errorf("%s logged %d entries named %s, want 1", method, total, action)
			continue
		}
		var details map[string]string
		if err := json.Unmarshal([]byte(fmt.Sprint(rows[0]["details"])), &details); err != nil || details["to"] != "ann@test.dev" {
			t.Errorf("details %v are not the JSON that was given: %v", rows[0]["details"], err)
		}
		if rows[0]["summary"] != "Sent \"Sales\" to\x01 Ann" {
			t.Errorf("summary = %q", rows[0]["summary"])
		}
	}
}

func TestAuditNamesAnExtensionWithARouterOfItsOwn(t *testing.T) {
	env := newEnv(t)
	router := http.NewServeMux()
	ok := func(http.ResponseWriter, *http.Request) {}
	router.HandleFunc("PUT /admin/api/ext/charts/{id}", ok)
	router.HandleFunc("POST /admin/api/ext/{name}/sales", ok)
	router.HandleFunc("POST /admin/{rest...}", ok)
	env.server.HandleExtension("charts", rbac.PermPageView, router)
	for _, tc := range []struct{ request, want string }{
		{"PUT charts/7", "200 ext.charts.update charts #7"},
		{"POST charts/sales", "200 ext.charts.create charts #<nil>"},
		{"POST charts/a/b", "200 ext.charts.create charts #<nil>"},
		{"PUT charts/a/b", "405 ext.charts.update charts #<nil>"},
		{"DELETE charts", "405 ext.charts.delete charts #<nil>"},
	} {
		method, path, _ := strings.Cut(tc.request, " ")
		doRaw(t, env, method, "/admin/api/ext/"+path, env.admin)
		rows, _ := auditRows(t, env, env.admin, "per_page=1")
		if got := fmt.Sprintf("%v %v %v #%v", rows[0]["status"], rows[0]["action"], rows[0]["object_type"], rows[0]["object_id"]); got != tc.want {
			t.Errorf("%s is logged as %s, want %s", tc.request, got, tc.want)
		}
	}

	env.server.HandleExtension("notes", rbac.PermPageView, http.NewServeMux())
	doRaw(t, env, "POST", "/admin/api/ext/notes", env.admin)
	if rows, total := auditRows(t, env, env.admin, "action=ext.notes.create"); total != 1 {
		t.Errorf("a request that the router answers with 404 is not logged as one to the extension: %v", rows)
	}
}

func TestAuditSearchIgnoresCase(t *testing.T) {
	env := newEnv(t)
	createPage(t, env, homePageID(t, env), "Q&A Über Uns", "qa")
	for _, q := range []string{"über", "ÜBER", "q&a", "Page.Create"} {
		if _, total := auditRows(t, env, env.admin, "action=page.create&q="+url.QueryEscape(q)); total == 0 {
			t.Errorf("%q finds nothing", q)
		}
	}
}

func TestAuditExportHasNoFormulas(t *testing.T) {
	env := newEnv(t)
	env.server.HandleExtension("notes", rbac.PermPageView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admin.Audit(r, `=HYPERLINK("http://evil.test")`)
	}))
	doRaw(t, env, "POST", "/admin/api/ext/notes", env.admin)
	body := doRaw(t, env, "GET", "/admin/api/audit/export.csv", env.admin).Body.String()
	if !strings.Contains(body, `"'=HYPERLINK(""http://evil.test"")"`) {
		t.Errorf("a spreadsheet would run the formula:\n%s", body)
	}
}

func TestDeletingWhatIsGoneIsNotFound(t *testing.T) {
	env := newEnv(t)
	for _, path := range []string{"media/77", "documents/77", "snippets/test_authors/77", "redirects/77", "sites/77"} {
		if w, out := doJSON(t, env, "DELETE", "/admin/api/"+path, env.admin, nil); w.Code != http.StatusNotFound {
			t.Errorf("DELETE %s = %d %v, want 404", path, w.Code, out)
		}
	}
}
