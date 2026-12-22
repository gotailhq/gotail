package admin_test

import (
	"net/url"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/snippet"
)

// testProduct has columns whose names do not follow from the field names alone.
type testProduct struct {
	ID      uint `gorm:"primarykey"`
	Name    string
	EANCode string
	SKU     string `gorm:"column:stock_no"`
	Price   float64
}

func (testProduct) TableName() string                { return "test_products" }
func (testProduct) DisplayName() string              { return "Products" }
func (testProduct) ListFields() []string             { return []string{"Name", "EANCode", "SKU", "Price"} }
func (testProduct) SearchFields() []string           { return nil }
func (testProduct) EditFields() []snippet.FieldGroup { return nil }
func (testProduct) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (testProduct) Defaults() map[string]any         { return nil }

func searchTotal(t *testing.T, env *testEnv, list, query string) int {
	t.Helper()
	w, out := doJSON(t, env, "GET", "/admin/api/"+list+"q="+url.QueryEscape(query), env.admin, nil)
	if w.Code != 200 {
		t.Fatalf("%s %q: %d %v", list, query, w.Code, out)
	}
	return asInt(out["total"])
}

func TestSnippetSearchFindsEveryField(t *testing.T) {
	env := newEnv(t)
	for _, row := range []any{
		&testProduct{Name: "Kettle", EANCode: "590-7", SKU: "KT-1", Price: 24.5},
		&testProduct{Name: "Toaster", EANCode: "111-2", SKU: "TO-1", Price: 31},
	} {
		if err := env.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{"kettle", "590-7", "kt-1", "24.5"} {
		if n := searchTotal(t, env, "snippets/test_products?", query); n != 1 {
			t.Errorf("%q found %d products, want 1", query, n)
		}
	}
}

func TestSnippetSearchUsesSearchFields(t *testing.T) {
	env := newEnv(t)
	bio := "Writes about tea"
	if err := env.db.Create(&author{Name: "Jane", Bio: &bio}).Error; err != nil {
		t.Fatal(err)
	}
	if n := searchTotal(t, env, "snippets/test_authors?", "tea"); n != 1 {
		t.Errorf("a search field that is not listed found %d authors, want 1", n)
	}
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
