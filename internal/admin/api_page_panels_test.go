package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gotail.org/core/page"
)

// panelledPage lays out both of its tabs, with a framework field in Content.
type panelledPage struct {
	page.BasePage `gorm:"embedded"`
	Headline      string  `json:"headline"`
	Body          string  `json:"body"`
	Note          *string `json:"note"`
}

func (p panelledPage) ContentType() string          { return "panels.PanelledPage" }
func (p panelledPage) TemplatePath() string         { return "" }
func (p panelledPage) AllowedParentTypes() []string { return nil }
func (p panelledPage) AllowedChildTypes() []string  { return nil }

func (p panelledPage) EditFields() []page.FieldGroup {
	return []page.FieldGroup{
		{Title: "Story", Fields: []string{"title", "Headline", "Body"}},
		{Title: "Extras", Fields: []string{"Note", "no_index"}},
	}
}

func (p panelledPage) PromoteFields() []page.FieldGroup {
	return []page.FieldGroup{{Title: "Sharing", Fields: []string{"slug", "meta_title", "og_image_id"}}}
}

// promoteOnlyPage lays out Promote alone, with one of its own fields in it.
type promoteOnlyPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string  `json:"body"`
	Deck          *string `json:"deck"`
}

func (p promoteOnlyPage) ContentType() string          { return "panels.PromoteOnlyPage" }
func (p promoteOnlyPage) TemplatePath() string         { return "" }
func (p promoteOnlyPage) AllowedParentTypes() []string { return nil }
func (p promoteOnlyPage) AllowedChildTypes() []string  { return nil }

func (p promoteOnlyPage) PromoteFields() []page.FieldGroup {
	return []page.FieldGroup{{Title: "Sharing", Fields: []string{"deck", "meta_title"}}}
}

// formOf creates a page and returns the fields of its edit form.
func formOf(t *testing.T, env *testEnv, contentType, slug string) []map[string]any {
	t.Helper()
	var root struct{ ID uint }
	if err := env.db.Table("gotail_pages").Where("path = ?", "root").Scan(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": contentType, "title": "Panels", "slug": slug,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+fmt.Sprint(out["id"]), env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("load page: %d %s", w.Code, w.Body.String())
	}
	var fields []map[string]any
	for _, raw := range out["fields"].([]any) {
		fields = append(fields, raw.(map[string]any))
	}
	return fields
}

func TestPagePanelsLayOutBothTabs(t *testing.T) {
	env := newEnv(t)
	fields := formOf(t, env, "panels.PanelledPage", "panels")

	type at struct{ tab, group string }
	got := map[string]at{}
	var order []string
	for _, f := range fields {
		name := fmt.Sprint(f["name"])
		order = append(order, name)
		tab, _ := f["tab"].(string)
		group, _ := f["group"].(string)
		got[name] = at{tab, group}
	}

	want := []struct {
		name, tab, group string
	}{
		{"title", "Content", "Story"},
		{"headline", "Content", "Story"},
		{"body", "Content", "Story"},
		{"note", "Content", "Extras"},
		{"no_index", "Content", "Extras"}, // a framework field, pulled into Content
		{"slug", "Promote", "Sharing"},
		{"meta_title", "Promote", "Sharing"},
		{"og_image_id", "Promote", "Sharing"},
	}
	if len(order) != len(want) {
		t.Fatalf("form has %d fields (%v), want %d", len(order), order, len(want))
	}
	for i, w := range want {
		if order[i] != w.name {
			t.Errorf("field %d = %q, want %q", i, order[i], w.name)
		}
		if got[w.name].tab != w.tab || got[w.name].group != w.group {
			t.Errorf("%s is in tab %q group %q, want %q / %q", w.name, got[w.name].tab, got[w.name].group, w.tab, w.group)
		}
	}

	for _, hidden := range []string{"og_title", "og_description", "canonical_url"} {
		if _, present := got[hidden]; present {
			t.Errorf("%s is still offered although PromoteFields does not list it", hidden)
		}
	}
}

// The default tab has to leave out what the other one took, or both would offer it.
func TestPromoteOnlyDeclaration(t *testing.T) {
	env := newEnv(t)
	fields := formOf(t, env, "panels.PromoteOnlyPage", "promote-only")

	type at struct{ tab, group string }
	got := map[string]at{}
	var order []string
	for _, f := range fields {
		name := fmt.Sprint(f["name"])
		order = append(order, name)
		tab, _ := f["tab"].(string)
		group, _ := f["group"].(string)
		got[name] = at{tab, group}
	}

	want := []struct {
		name, tab, group string
	}{
		{"title", "Content", ""}, // Content is undeclared: the default layout, flat
		{"body", "Content", ""},
		{"deck", "Promote", "Sharing"}, // the type's own field, moved to Promote
		{"meta_title", "Promote", "Sharing"},
	}
	if len(order) != len(want) {
		t.Fatalf("form has %d fields (%v), want %d", len(order), order, len(want))
	}
	for i, w := range want {
		if order[i] != w.name {
			t.Errorf("field %d = %q, want %q", i, order[i], w.name)
		}
		if got[w.name].tab != w.tab || got[w.name].group != w.group {
			t.Errorf("%s is in tab %q group %q, want %q / %q", w.name, got[w.name].tab, got[w.name].group, w.tab, w.group)
		}
	}

	for _, hidden := range []string{"meta_description", "og_title", "og_description", "og_image_id", "canonical_url", "no_index"} {
		if _, present := got[hidden]; present {
			t.Errorf("%s is still offered although PromoteFields does not list it", hidden)
		}
	}
}

// Every field has to be known to the panel validation, or no panel could place it.
func TestDefaultPageFormIsUnchanged(t *testing.T) {
	env := newEnv(t)
	fields := formOf(t, env, "test.TestPage", "default-form")

	var order []string
	for _, f := range fields {
		name := fmt.Sprint(f["name"])
		order = append(order, name)
		// A field without a tab would fall into the first one.
		tab, _ := f["tab"].(string)
		if tab != "Content" && tab != "Promote" {
			t.Errorf("%s has tab %q, want Content or Promote", name, tab)
		}
		if group, _ := f["group"].(string); group != "" {
			t.Errorf("%s is grouped under %q although the type declares no panels", name, group)
		}
		if _, ok := page.FieldName(&testPage{}, name); !ok {
			t.Errorf("the form offers %q, which the panel validation does not know", name)
		}
	}
	want := []string{"title", "body", "slug", "meta_title", "meta_description", "og_title", "og_description", "og_image_id", "canonical_url", "no_index"}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Errorf("default form = %v, want %v", order, want)
	}
	promoteFields := map[string]bool{
		"slug": true, "meta_title": true, "meta_description": true,
		"og_title": true, "og_description": true, "og_image_id": true,
		"canonical_url": true, "no_index": true,
	}
	for _, f := range fields {
		name := fmt.Sprint(f["name"])
		tab, _ := f["tab"].(string)
		want := "Content"
		if promoteFields[name] {
			want = "Promote"
		}
		if tab != want {
			t.Errorf("%s is in tab %q, want %q", name, tab, want)
		}
	}
}

// Nobody could change the address of a page by hand there.
func TestTheAddressFollowsTheTitleWhereTheFormHasNoSlug(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	addPage(t, env, home, "panels.PromoteOnlyPage", "The first ferry", "the-first-ferry")
	path := addPage(t, env, home, "panels.PromoteOnlyPage", "The ferry", "the-ferry")
	rename := func(path, title string) string {
		t.Helper()
		ask(t, env, "PUT", path, map[string]string{"title": title, "body": "Text"})
		return fmt.Sprint(ask(t, env, "GET", path, nil)["page"].(map[string]any)["url"])
	}
	if got := rename(path, "The night ferry"); got != "/home/the-night-ferry" {
		t.Errorf("a new page is at %s", got)
	}
	for _, title := range []string{"!", strings.Repeat("ferry ", 50)} { // no slug, or one that is too long
		if got := rename(path, title); got != "/home/the-night-ferry" {
			t.Errorf("with the title %q it is at %s", title, got)
		}
		rename(path, "The night ferry")
	}
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"title": "The first ferry"}); w.Code != http.StatusConflict {
		t.Errorf("with the title of another page: %d %v", w.Code, out)
	}
	ask(t, env, "POST", path+"/publish", nil)
	if got := rename(path, "The day ferry"); got != "/home/the-night-ferry" {
		t.Errorf("once it is online it is at %s", got)
	}
	if got := rename(addPage(t, env, home, "panels.PromoteOnlyPage", "The old ferry", "ferry"), "The older ferry"); got != "/home/ferry" {
		t.Errorf("with a slug of its own a page is at %s", got)
	}
	if got := rename(addPage(t, env, home, testPageType, "The slow ferry", "the-slow-ferry"), "The slower ferry"); got != "/home/the-slow-ferry" {
		t.Errorf("where the form has a slug a page is at %s", got)
	}
}
