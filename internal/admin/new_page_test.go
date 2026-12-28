package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/page"
)

type catalogPage struct{ page.BasePage }

type leafPage struct{ page.BasePage }

func (catalogPage) ContentType() string          { return "test.CatalogPage" }
func (catalogPage) DisplayName() string          { return "Catalogue" }
func (catalogPage) AllowedParentTypes() []string { return nil }
func (catalogPage) AllowedChildTypes() []string  { return []string{"test.LeafPage"} }
func (catalogPage) TemplatePath() string         { return "" }
func (leafPage) ContentType() string             { return "test.LeafPage" }
func (leafPage) AllowedParentTypes() []string    { return []string{"test.CatalogPage"} }
func (leafPage) AllowedChildTypes() []string     { return page.NoTypes }
func (leafPage) TemplatePath() string            { return "" }

func TestTheUsualPageTypeIsSuggested(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	suggested := func(parent any) string {
		t.Helper()
		_, out := doJSON(t, env, "GET", fmt.Sprint("/admin/api/pages/new?parent=", parent), env.admin, nil)
		for _, o := range fieldByName(t, out, "content_type")["options"].([]any) {
			if option := o.(map[string]any); option["selected"] == true {
				return option["value"].(string)
			}
		}
		return ""
	}
	add := func(parent any, contentType, slug string) string {
		t.Helper()
		w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{"parent": fmt.Sprint(parent), "content_type": contentType, "title": slug, "slug": slug})
		if w.Code != http.StatusCreated {
			t.Fatalf("%s under %v: %d %v", contentType, parent, w.Code, out)
		}
		return fmt.Sprint(out["id"])
	}
	if got := suggested(home); got == "" || got == "test.TestPage" {
		t.Errorf("below an empty front page it is %q", got)
	}
	news := add(home, "test.TestPage", "news")
	for _, slug := range []string{"a", "b"} {
		add(home, "test.CatalogPage", slug)
	}
	add(news, "test.TestPage", "c")
	add(news, "test.TestPage", "d")
	empty := add(home, "test.TestPage", "empty")
	for parent, want := range map[string]string{fmt.Sprint(home): "test.CatalogPage", news: "test.TestPage", empty: "test.TestPage"} {
		if got := suggested(parent); got != want {
			t.Errorf("below %s it is %s, want %s", parent, got, want)
		}
	}
}

func TestOnlyFittingPageTypesAreOffered(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	add := func(parent any, contentType, slug string) string {
		t.Helper()
		w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{"parent": fmt.Sprint(parent), "content_type": contentType, "title": slug, "slug": slug})
		if w.Code != http.StatusCreated {
			t.Fatalf("%s under %v: %d %v", contentType, parent, w.Code, out)
		}
		return fmt.Sprint(out["id"])
	}
	catalog := add(home, "test.CatalogPage", "catalog")
	leaf := add(catalog, "test.LeafPage", "leaf")
	offered := func(parent string) string {
		t.Helper()
		w, out := doJSON(t, env, "GET", "/admin/api/pages/new?parent="+parent, env.admin, nil)
		if w.Code != http.StatusOK || fieldByName(t, out, "parent")["value"] != parent {
			t.Fatalf("the form under %s: %d %v", parent, w.Code, out)
		}
		var labels []string
		options, _ := fieldByName(t, out, "content_type")["options"].([]any)
		for _, o := range options {
			labels = append(labels, o.(map[string]any)["label"].(string))
		}
		return strings.Join(labels, ", ")
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/sites", env.admin, map[string]string{"hostname": "localhost", "root_page": fmt.Sprint(home), "is_default_site": "1"}); w.Code != http.StatusCreated {
		t.Fatalf("the default site: %d %v", w.Code, out)
	}
	_, suggested := doJSON(t, env, "GET", "/admin/api/pages/new", env.admin, nil)
	if got := fmt.Sprintf("%v %v %v", fieldByName(t, suggested, "parent")["value"], suggested["parent_url"], suggested["crumbs"]); got != fmt.Sprintf("%d / [map[label:Pages url:/pages] map[label:Home url:/pages?section=%d]]", home, home) {
		t.Errorf("without a parent, a new page goes to %s", got)
	}
	if got := offered("0"); !strings.Contains(got, "Test page, ") || !strings.Contains(got, "Catalogue") || strings.Contains(got, "Leaf") {
		t.Errorf("at the top level the form offers %s", got)
	}
	if got := offered(catalog); got != "Leaf page" {
		t.Errorf("under a catalogue the form offers %s", got)
	}
	if got := offered(leaf); got != "" {
		t.Errorf("under a leaf the form offers %s", got)
	}
	if w := doRaw(t, env, "GET", "/admin/api/pages/new?parent=999", env.admin); w.Code != http.StatusNotFound {
		t.Errorf("under a page that is gone: %d", w.Code)
	}

	row := func(query string) map[string]any {
		t.Helper()
		_, out := doJSON(t, env, "GET", "/admin/api/pages?"+query, env.admin, nil)
		rows := out["rows"].([]any)
		if len(rows) != 1 || out["total"] != 1.0 {
			t.Fatalf("%s: %v", query, out)
		}
		return rows[0].(map[string]any)
	}
	if r := row("flat=true&q=leaf"); r["type_label"] != "Leaf page" || r["takes_pages"] != false || r["location"] != "Home › catalog" {
		t.Errorf("a leaf is listed as %v", r)
	}
	if r := row(fmt.Sprintf("parent_id=%d", home)); r["type_label"] != "Catalogue" || r["takes_pages"] != true || r["location"] != nil {
		t.Errorf("a catalogue is listed as %v", r)
	}
	for child, want := range map[string]bool{"test.LeafPage": true, testPageType: false} {
		if r := row(fmt.Sprintf("parent_id=%d&child_type=%s", home, child)); r["takes_pages"] != want {
			t.Errorf("a catalogue takes a %s: %v", child, r["takes_pages"])
		}
	}
	if out := ask(t, env, "GET", "/admin/api/pages?child_type=test.LeafPage", nil); out["takes_pages"] != false {
		t.Error("a leaf is offered the top level")
	}
	_, results, _ := bulk(t, env, env.admin, "move", []uint{mustID(t, leaf)}, map[string]any{"parent": home})
	if results[0].Error != "A page of the type “Leaf page” cannot be placed under “Home”." {
		t.Errorf("the refused move says %q", results[0].Error)
	}
}

func TestOneLevelOfTheTreeInPages(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	for i := range 5 {
		createPage(t, env, home, fmt.Sprint("Page ", i), fmt.Sprint("page-", 9-i))
	}
	_, out := doJSON(t, env, "GET", fmt.Sprintf("/admin/api/pages?parent_id=%d&page=2&per_page=2", home), env.admin, nil)
	rows := out["rows"].([]any)
	if out["total"] != 5.0 || len(rows) != 2 || rows[0].(map[string]any)["title"] != "Page 2" || rows[1].(map[string]any)["title"] != "Page 3" {
		t.Errorf("the second two of five pages: %v", out)
	}
}

func TestUsersCanBeSearched(t *testing.T) {
	env := newEnv(t)
	for i := range 4 {
		if _, err := createAccount(env.db, fmt.Sprintf("member%d@test.dev", i), "pw", "Mira", fmt.Sprint("Holm", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]string{
		"q=HOLM2+mira":                 "1: member2@test.dev",
		"q=mira&page=2&per_page=3":     "4: member3@test.dev",
		"q=mira+nobody":                "0: ",
		"page=1&per_page=2":            "6: admin@test.dev editor@test.dev",
		"q=member&page=9&per_page=100": "4: ",
	} {
		_, out := doJSON(t, env, "GET", "/admin/api/users?"+query, env.admin, nil)
		var emails []string
		for _, u := range out["users"].([]any) {
			emails = append(emails, u.(map[string]any)["email"].(string))
		}
		if got := fmt.Sprintf("%v: %s", out["total"], strings.Join(emails, " ")); got != want {
			t.Errorf("%s finds %s, want %s", query, got, want)
		}
	}
}
