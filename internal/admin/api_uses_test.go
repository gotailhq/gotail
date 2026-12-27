package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/rbac"
)

func TestARecordTellsWhereItIsUsed(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	pic := uploadFile(t, env, "/admin/api/media/upload", "pier.jpg", makeJPEG(t, 20, 20))
	add := func(title string, values map[string]string) string {
		t.Helper()
		values["parent"], values["content_type"], values["title"], values["slug"] = fmt.Sprint(home), "test.PosterPage", title, strings.ToLower(title)
		path := fmt.Sprintf("/admin/api/pages/%v", ask(t, env, "POST", "/admin/api/pages", values)["id"])
		ask(t, env, "PUT", path, values)
		return path
	}
	online := add("Pier", map[string]string{"cover": fmt.Sprint(pic)})
	ask(t, env, "POST", online+"/publish", nil)
	changed := add("Boats", map[string]string{})
	ask(t, env, "POST", changed+"/publish", nil)
	ask(t, env, "PUT", changed, map[string]string{"cover": fmt.Sprint(pic)})
	if err := env.db.Create(&poster{ID: 4, Text: "Regatta", Picture: media.ImageRef(pic)}).Error; err != nil {
		t.Fatal(err)
	}

	path := fmt.Sprintf("/admin/api/media/%d/uses", pic)
	told := func(session string) string {
		t.Helper()
		w, out := doJSON(t, env, "GET", path, session, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %v", w.Code, out)
		}
		var words []string
		for _, use := range out["uses"].([]any) {
			u := use.(map[string]any)
			words = append(words, fmt.Sprintf("%v (%v) %v live=%v draft=%v", u["title"], u["type"], u["url"], u["live"] == true, u["is_draft"] == true))
		}
		return fmt.Sprintf("%s; %v of %v, %v hidden", strings.Join(words, ", "), len(words), out["total"], out["hidden"])
	}
	page := func(api string) string { return strings.TrimPrefix(api, "/admin/api") }
	want := fmt.Sprintf("Pier (Poster page) %s live=true draft=false, Boats (Poster page) %s live=true draft=true, Regatta (Posters) /snippets/test_posters/4 live=false draft=false; 3 of 3, 0 hidden", page(online), page(changed))
	if got := told(env.admin); got != want {
		t.Errorf("the picture is used on\n%s\nwant\n%s", got, want)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermMediaView)
	if got, want := told(env.editor), "; 0 of 0, 3 hidden"; got != want {
		t.Errorf("somebody who may not see pages and snippets reads\n%s\nwant\n%s", got, want)
	}

	for path, want := range map[string]int{
		"/admin/api/documents/1/uses":             http.StatusOK,
		"/admin/api/pages/uses":                   http.StatusOK,
		"/admin/api/snippets/test_authors/1/uses": http.StatusOK,
		"/admin/api/snippets/nothing/1/uses":      http.StatusNotFound,
		"/admin/api/media/none/uses":              http.StatusBadRequest,
	} {
		if w, out := doJSON(t, env, "GET", path, env.admin, nil); w.Code != want {
			t.Errorf("%s: %d %v, want %d", path, w.Code, out, want)
		}
	}
}

func TestPagesTellWhatLinksToThem(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	add := func(parent any, title string, links ...string) string {
		t.Helper()
		var items []string
		for _, to := range links {
			items = append(items, fmt.Sprintf(`{"type":"page_chooser","value":%s}`, to))
		}
		values := map[string]string{"parent": fmt.Sprint(parent), "content_type": "test.PosterPage", "title": title, "slug": strings.ToLower(title), "body": fmt.Sprintf(`{"items":[%s]}`, strings.Join(items, ","))}
		id := fmt.Sprint(ask(t, env, "POST", "/admin/api/pages", values)["id"])
		ask(t, env, "PUT", "/admin/api/pages/"+id, values)
		return id
	}
	boats := add(home, "Boats")
	quay := add(home, "Quay")
	ferry := add(boats, "Ferry", boats) // goes along
	add(home, "News", boats, quay)
	add(home, "Prices", ferry)

	for ids, want := range map[string]string{
		boats:              "News",
		ferry:              "Prices",
		boats + "," + quay: "News",
		boats + ",0,x":     "News",
		quay + "," + ferry: "News Prices",
		"":                 "",
	} {
		_, out := doJSON(t, env, "GET", "/admin/api/pages/uses?ids="+ids, env.admin, nil)
		var titles []string
		for _, use := range out["uses"].([]any) {
			titles = append(titles, fmt.Sprint(use.(map[string]any)["title"]))
		}
		if got := strings.Join(titles, " "); got != want {
			t.Errorf("to %q links %q, want %q", ids, got, want)
		}
	}
}

func TestPageUsesAreBounded(t *testing.T) {
	env := newEnv(t)
	ids := strings.TrimSuffix(strings.Repeat("1,", 201), ",")
	w, out := doJSON(t, env, "GET", "/admin/api/pages/uses?ids="+ids, env.admin, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "At most 200") {
		t.Errorf("a uses query for 201 pages: %d %v, want 400 and a limit", w.Code, out)
	}
}
