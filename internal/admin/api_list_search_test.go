package admin_test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/snippet"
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

// The list finds an entry by all of its texts, and whoever looks for a name has it at the top.
func TestAListOfSnippetsFindsEveryText(t *testing.T) {
	env := newEnv(t)
	for _, who := range [][2]string{{"Jane", "Writes about tea with Ada"}, {"Adamina", ""}, {"Old Ada", ""}, {"Ada", "Sails"}, {"Bo", "Ada has taught him"}} {
		if err := env.db.Create(&author{Name: who[0], Bio: &who[1]}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for text, want := range map[string]string{
		"tea": "[Jane]", "ada": "[Ada Adamina Old Ada Jane Bo]", "ada old": "[Old Ada]", "jane tea": "[Jane]", "tea coffee": "[]", "": "[Jane Adamina Old Ada Ada Bo]",
		"authors": "[]", "%": "[]", " ": "[Jane Adamina Old Ada Ada Bo]",
	} {
		w, out := doJSON(t, env, "GET", "/admin/api/snippets/test_authors?q="+url.QueryEscape(text), env.admin, nil)
		names := []string{}
		rows, _ := out["rows"].([]any)
		for _, row := range rows {
			names = append(names, fmt.Sprint(row.(map[string]any)["cells"].([]any)[0]))
		}
		if got := fmt.Sprint(names); got != want || asInt(out["total"]) != len(names) {
			t.Errorf("%q finds %s, want %s (%d, %v in all)", text, got, want, w.Code, out["total"])
		}
	}
}

// An entry without a field for its name is called in the search of the admin as in its list, and the name of its type finds none of them.
func TestTheNameOfAnEntryInTheSearch(t *testing.T) {
	env := newEnv(t)
	sea, none := "By the sea", "Without a text, by the sea"
	if err := env.db.Create(&[]poster{{Text: "Lighthouse", Note: &sea}, {Text: "Harbour", Note: &sea}, {Note: &none}}).Error; err != nil {
		t.Fatal(err)
	}
	if n := searchTotal(t, env, "snippets/test_posters?", "poster"); n != 0 {
		t.Errorf("the name of the type finds %d of its entries", n)
	}
	_, out := doJSON(t, env, "GET", "/admin/api/search?q=sea", env.admin, nil)
	var titles []string
	for _, section := range out["sections"].([]any) {
		for _, result := range section.(map[string]any)["results"].([]any) {
			titles = append(titles, fmt.Sprint(result.(map[string]any)["title"]))
		}
	}
	slices.Sort(titles)
	if got := strings.Join(titles, ", "); got != "Harbour, Lighthouse, Posters" {
		t.Errorf("the search of the admin has %s", got)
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
