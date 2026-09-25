package admin_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// panelledPage is a page type that lays both of its tabs out itself: the title
// and the page's fields under two Content headings, a framework field (no_index)
// pulled into Content, and a Promote tab that keeps only three of the fields it
// would otherwise hold.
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

// promoteOnlyPage lays out Promote alone. Its Content tab keeps the default — the
// title then its fields — and has to know that the Promote panel took one of them.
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

// formOf creates a page of the given type and answers with its edit form, in the
// order the editor receives it.
func formOf(t *testing.T, env *testEnv, contentType, slug string) []map[string]any {
	t.Helper()
	var root struct{ ID uint }
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil {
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

// TestPagePanelsLayOutBothTabs: a type's panels decide what each tab holds — the
// order, the sections, what is hidden, and which framework fields it places.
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

	// The declared panels, in declaration order: the title is the first field of
	// the panel that placed it, not a field the framework added on its own.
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

	// Promote was declared, so the SEO fields it did not list are hidden — which
	// is how a project turns off the ones it does not use.
	for _, hidden := range []string{"og_title", "og_description", "canonical_url"} {
		if _, present := got[hidden]; present {
			t.Errorf("%s is still offered although PromoteFields does not list it", hidden)
		}
	}
}

// TestPromoteOnlyDeclaration: declaring one tab leaves the other alone, and the
// tab that keeps its default has to know what the declared one took — otherwise
// the same field is offered by both, once under its heading and once in the flat
// default form.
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

	// Promote was declared, so the SEO fields it did not list are hidden here too.
	for _, hidden := range []string{"meta_description", "og_title", "og_description", "og_image_id", "canonical_url", "no_index"} {
		if _, present := got[hidden]; present {
			t.Errorf("%s is still offered although PromoteFields does not list it", hidden)
		}
	}
}

// TestDefaultPageFormIsUnchanged: a type that declares nothing keeps the form it
// has always had — title, its own fields flat, then the slug and the SEO fields —
// and every field it offers is a name the panel validation accepts, so a
// framework field added later cannot quietly become unplaceable.
func TestDefaultPageFormIsUnchanged(t *testing.T) {
	env := newEnv(t)
	fields := formOf(t, env, "test.TestPage", "default-form")

	var order []string
	for _, f := range fields {
		name := fmt.Sprint(f["name"])
		order = append(order, name)
		// Every field belongs to exactly one of the two tabs: a field with no tab
		// falls into the first one, which would put the SEO fields inside Content.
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
