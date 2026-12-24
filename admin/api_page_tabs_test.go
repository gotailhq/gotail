package admin_test

import (
	"fmt"
	"net/http"
	"testing"
)

// fieldTabs maps each field of the page form to its tab.
func fieldTabs(t *testing.T, env *testEnv, pageID string) map[string]string {
	t.Helper()
	w, out := doJSON(t, env, "GET", "/admin/api/pages/"+pageID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("load page %s: %d %s", pageID, w.Code, w.Body.String())
	}
	tabs := map[string]string{}
	for _, raw := range out["fields"].([]any) {
		f := raw.(map[string]any)
		tab, _ := f["tab"].(string)
		tabs[fmt.Sprint(f["name"])] = tab
	}
	return tabs
}

// fieldValues returns the fields of the page form by name.
func fieldValues(t *testing.T, env *testEnv, pageID string) map[string]map[string]any {
	t.Helper()
	w, out := doJSON(t, env, "GET", "/admin/api/pages/"+pageID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("load page %s: %d %s", pageID, w.Code, w.Body.String())
	}
	values := map[string]map[string]any{}
	for _, raw := range out["fields"].([]any) {
		f := raw.(map[string]any)
		values[fmt.Sprint(f["name"])] = f
	}
	return values
}

func newTestPage(t *testing.T, env *testEnv, slug string) string {
	t.Helper()
	var root struct{ ID uint }
	if err := env.db.Table("gotail_pages").Where("path = ?", "root").Scan(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Tabs", "slug": slug,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	return fmt.Sprint(out["id"])
}

func TestPageFormTabs(t *testing.T) {
	env := newEnv(t)
	id := newTestPage(t, env, "tabs")

	tabs := fieldTabs(t, env, id)
	for field, want := range map[string]string{
		"title":            "Content",
		"body":             "Content", // the page type's own field
		"slug":             "Promote",
		"meta_title":       "Promote",
		"meta_description": "Promote",
		"og_title":         "Promote",
		"og_description":   "Promote",
		"og_image_id":      "Promote",
		"canonical_url":    "Promote",
		"no_index":         "Promote",
	} {
		if got := tabs[field]; got != want {
			t.Errorf("%s is in tab %q, want %q", field, got, want)
		}
	}

	// Panels group the fields of a snippet, they do not split them into tabs.
	var snippetTabs []string
	w, out := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("snippet form: %d %s", w.Code, w.Body.String())
	}
	for _, raw := range out["fields"].([]any) {
		tab, _ := raw.(map[string]any)["tab"].(string)
		snippetTabs = append(snippetTabs, tab)
	}
	for _, tab := range snippetTabs {
		if tab != "" {
			t.Errorf("a snippet field claims tab %q, want none", tab)
		}
	}
}

func TestPageSEOFieldsRoundTrip(t *testing.T) {
	env := newEnv(t)
	id := newTestPage(t, env, "seo-round-trip")

	w, out := doJSON(t, env, "PUT", "/admin/api/pages/"+id, env.admin, map[string]string{
		"title":            "Tabs",
		"slug":             "seo-round-trip",
		"meta_title":       "Meta title",
		"meta_description": "Meta description",
		"og_title":         "Social title",
		"og_description":   "Social description",
		"canonical_url":    "https://example.com/canonical",
		"no_index":         "1",
		"body":             "the body",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %v", w.Code, out)
	}

	values := fieldValues(t, env, id)
	for field, want := range map[string]string{
		"meta_title":       "Meta title",
		"meta_description": "Meta description",
		"og_title":         "Social title",
		"og_description":   "Social description",
		"canonical_url":    "https://example.com/canonical",
		"body":             "the body",
	} {
		if got := fmt.Sprint(values[field]["value"]); got != want {
			t.Errorf("%s = %q, want %q", field, got, want)
		}
	}
	if checked, _ := values["no_index"]["checked"].(bool); !checked {
		t.Error("no_index was not saved as checked")
	}

	// An SEO-only edit has to count as unpublished, or Publish stays disabled.
	if w, out := doJSON(t, env, "POST", "/admin/api/pages/"+id+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+id, env.admin, map[string]string{
		"title": "Tabs", "slug": "seo-round-trip", "og_title": "Changed social title",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save social title: %d %v", w.Code, out)
	}
	_, page := doJSON(t, env, "GET", "/admin/api/pages/"+id, env.admin, nil)
	meta := page["page"].(map[string]any)
	if pending, _ := meta["has_unpublished_changes"].(bool); !pending {
		t.Error("an SEO-only edit did not mark the live page as having unpublished changes")
	}
	if got := fmt.Sprint(fieldValues(t, env, id)["og_title"]["value"]); got != "Changed social title" {
		t.Errorf("og_title = %q after republishing, want the saved value", got)
	}

	// A cleared image is stored as NULL, not as a reference to row 0.
	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+id, env.admin, map[string]string{
		"title": "Tabs", "slug": "seo-round-trip", "og_image_id": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("clear social image: %d %v", w.Code, out)
	}
	var stored struct {
		OGImageID *uint
	}
	if err := env.db.Table("gotail_pages").Where("id = ?", id).Scan(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.OGImageID != nil {
		t.Errorf("cleared social image is stored as %d, want nothing", *stored.OGImageID)
	}
}

// The editor opens the first tab that holds a field named here.
func TestPageSaveBlamesFields(t *testing.T) {
	env := newEnv(t)
	id := newTestPage(t, env, "blamed")

	w, out := doJSON(t, env, "PUT", "/admin/api/pages/"+id, env.admin, map[string]string{
		"title": "", "slug": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty title and slug: %d %v", w.Code, out)
	}
	blamed, _ := out["fields"].([]any)
	if len(blamed) != 2 || fmt.Sprint(blamed[0]) != "title" || fmt.Sprint(blamed[1]) != "slug" {
		t.Errorf("blamed fields = %v, want [title slug]", out["fields"])
	}

	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+id, env.admin, map[string]string{
		"title": "Tabs", "slug": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty slug: %d %v", w.Code, out)
	}
	if blamed, _ := out["fields"].([]any); len(blamed) != 1 || fmt.Sprint(blamed[0]) != "slug" {
		t.Errorf("blamed fields = %v, want [slug]", out["fields"])
	}

	// The form name, not the Go name: the editor looks the field up by it.
	var root struct{ ID uint }
	if err := env.db.Table("gotail_pages").Where("path = ?", "root").Scan(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.ReqPage", "title": "Reqs", "slug": "reqs",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create required-field page: %d %v", w.Code, out)
	}
	w, out = doJSON(t, env, "PUT", "/admin/api/pages/"+fmt.Sprint(out["id"]), env.admin, map[string]string{
		"title": "Reqs", "slug": "reqs", "headline": "",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing required field: %d %v", w.Code, out)
	}
	if blamed, _ := out["fields"].([]any); len(blamed) != 1 || fmt.Sprint(blamed[0]) != "headline" {
		t.Errorf("blamed fields = %v, want [headline]", out["fields"])
	}
}
