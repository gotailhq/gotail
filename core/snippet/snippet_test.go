package snippet_test

import (
	"context"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/testutil"
)

// Author is a fixture snippet model.
type Author struct {
	ID       uint   `gorm:"primarykey"`
	Name     string `gorm:"size:200"`
	Bio      string `gorm:"type:text"`
	IsActive bool   `gorm:"default:true"`
}

func (Author) TableName() string      { return "authors" }
func (Author) DisplayName() string    { return "Authors" }
func (Author) ListFields() []string   { return []string{"Name", "Bio"} }
func (Author) SearchFields() []string { return []string{"Name", "Bio"} }
func (Author) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{
		{Title: "Profile", Fields: []string{"Name", "Bio", "IsActive"}},
	}
}

func (Author) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{Icon: "users"}
}
func (Author) Defaults() map[string]any { return map[string]any{"IsActive": true} }

func setup(t *testing.T) (*snippet.Repository[Author], *gorm.DB) {
	t.Helper()
	db := testutil.NewTestDB(t, &Author{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&Author{})
	return snippet.NewRepository[Author](db), db
}

func TestRegistry(t *testing.T) {
	repo, _ := setup(t)
	_ = repo

	reg, ok := snippet.LookupSnippet("authors")
	if !ok {
		t.Fatal("authors not registered")
	}
	if reg.DisplayName != "Authors" || reg.Meta.Icon != "users" {
		t.Errorf("registration = %+v", reg)
	}

	a := reg.New().(*Author)
	b := reg.New().(*Author)
	if a == b {
		t.Error("factory must return distinct instances")
	}

	all := snippet.AllSnippets()
	if len(all) != 1 || all[0].DisplayName != "Authors" {
		t.Errorf("AllSnippets = %+v", all)
	}
}

// brokenAuthor lists a field the model does not have.
type brokenAuthor struct {
	ID uint `gorm:"primarykey"`
}

func (brokenAuthor) TableName() string      { return "broken_authors" }
func (brokenAuthor) DisplayName() string    { return "Broken" }
func (brokenAuthor) ListFields() []string   { return nil }
func (brokenAuthor) SearchFields() []string { return nil }
func (brokenAuthor) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "X", Fields: []string{"Name"}}}
}
func (brokenAuthor) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }
func (brokenAuthor) Defaults() map[string]any  { return nil }

func TestRegisterRejectsUnknownEditField(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic for unknown EditFields name")
		}
	}()
	snippet.RegisterSnippet(&brokenAuthor{})
}

// Fixtures exercising the Defaults() validation failures.
type badDefaultUnknown struct {
	ID   uint `gorm:"primarykey"`
	Name string
}

func (badDefaultUnknown) TableName() string      { return "bad_default_unknown" }
func (badDefaultUnknown) DisplayName() string    { return "Bad Default Unknown" }
func (badDefaultUnknown) ListFields() []string   { return nil }
func (badDefaultUnknown) SearchFields() []string { return nil }
func (badDefaultUnknown) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "X", Fields: []string{"Name"}}}
}
func (badDefaultUnknown) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

// A default for a field the model does not have.
func (badDefaultUnknown) Defaults() map[string]any { return map[string]any{"nope": "x"} }

type badDefaultHidden struct {
	ID   uint `gorm:"primarykey"`
	Name string
	Bio  *string
}

func (badDefaultHidden) TableName() string      { return "bad_default_hidden" }
func (badDefaultHidden) DisplayName() string    { return "Bad Default Hidden" }
func (badDefaultHidden) ListFields() []string   { return nil }
func (badDefaultHidden) SearchFields() []string { return nil }

// Bio is optional, so it may be hidden; its default is what must fail.
func (badDefaultHidden) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "X", Fields: []string{"Name"}}}
}
func (badDefaultHidden) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }
func (badDefaultHidden) Defaults() map[string]any  { return map[string]any{"Bio": "hidden"} }

type badDefaultType struct {
	ID   uint `gorm:"primarykey"`
	Name string
}

func (badDefaultType) TableName() string      { return "bad_default_type" }
func (badDefaultType) DisplayName() string    { return "Bad Default Type" }
func (badDefaultType) ListFields() []string   { return nil }
func (badDefaultType) SearchFields() []string { return nil }
func (badDefaultType) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "X", Fields: []string{"Name"}}}
}
func (badDefaultType) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

// A bool default for a string field.
func (badDefaultType) Defaults() map[string]any { return map[string]any{"Name": true} }

type badDefaultOverflow struct {
	ID    uint `gorm:"primarykey"`
	Count int8
}

func (badDefaultOverflow) TableName() string      { return "bad_default_overflow" }
func (badDefaultOverflow) DisplayName() string    { return "Bad Default Overflow" }
func (badDefaultOverflow) ListFields() []string   { return nil }
func (badDefaultOverflow) SearchFields() []string { return nil }
func (badDefaultOverflow) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "X", Fields: []string{"Count"}}}
}
func (badDefaultOverflow) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

// An integer default that does not fit the field's width.
func (badDefaultOverflow) Defaults() map[string]any { return map[string]any{"Count": int(300)} }

func TestRegisterRejectsBadDefaults(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	cases := []struct {
		name  string
		model snippet.SnippetInterface
	}{
		{"unknown key", badDefaultUnknown{}},
		{"hidden field", badDefaultHidden{}},
		{"wrong type", badDefaultType{}},
		{"integer overflow", badDefaultOverflow{}},
	}
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic for %s default", c.name)
				}
			}()
			snippet.RegisterSnippet(c.model)
		}()
	}
}

func TestRepositoryCRUD(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()

	a := &Author{Name: "Alice", Bio: "Writes books", IsActive: true}
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	if a.ID == 0 {
		t.Fatal("ID not populated after create")
	}

	got, err := repo.GetByID(ctx, a.ID)
	if err != nil || got.Name != "Alice" {
		t.Fatalf("GetByID = %+v, %v", got, err)
	}

	got.Bio = "Writes many books"
	if err := repo.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	again, _ := repo.GetByID(ctx, a.ID)
	if again.Bio != "Writes many books" {
		t.Errorf("update not persisted: %q", again.Bio)
	}

	if err := repo.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, a.ID); err == nil {
		t.Error("GetByID should fail after delete")
	}
}

func TestRepositoryList(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()

	for i, name := range []string{"Alpha", "Beta", "Gamma", "Delta"} {
		if err := repo.Create(ctx, &Author{Name: name}); err != nil {
			t.Fatal(err)
		}
		_ = i
	}

	page1, total, err := repo.List(ctx, snippet.ListOptions{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page1) != 2 || total != 4 {
		t.Fatalf("page1 = %d items, total = %d", len(page1), total)
	}

	page2, _, _ := repo.List(ctx, snippet.ListOptions{Page: 2, PageSize: 2})
	if len(page2) != 2 {
		t.Fatalf("page2 = %d items", len(page2))
	}

	desc, _, err := repo.List(ctx, snippet.ListOptions{PageSize: 10, SortBy: "name", SortDir: "desc"})
	if err != nil {
		t.Fatal(err)
	}
	if desc[0].Name != "Gamma" || desc[3].Name != "Alpha" {
		t.Errorf("sorted = %v", names(desc))
	}

	filt, totalF, err := repo.List(ctx, snippet.ListOptions{Filters: map[string]string{"name": "Beta"}})
	if err != nil || len(filt) != 1 || totalF != 1 {
		t.Fatalf("filter = %d items, total = %d, %v", len(filt), totalF, err)
	}

	if _, _, err := repo.List(ctx, snippet.ListOptions{SortBy: "nope"}); err == nil {
		t.Error("unknown sort field should be rejected")
	}
}

func TestRepositoryListKeepsTiesInOrder(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	if err := db.Exec("CREATE INDEX newest_first ON authors (name, id DESC)").Error; err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := repo.Create(ctx, &Author{Name: "Same"}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []uint
	for page := 1; page <= 2; page++ {
		rows, _, err := repo.List(ctx, snippet.ListOptions{Page: page, PageSize: 2, SortBy: "name"})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
	}
	if !slices.Equal(ids, []uint{1, 2, 3, 4}) {
		t.Errorf("rows with one name come as %v", ids)
	}
}

func TestRepositorySearch(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()

	if err := repo.Create(ctx, &Author{Name: "Alice Smith", Bio: "Poet"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, &Author{Name: "Bob Jones", Bio: "Novelist"}); err != nil {
		t.Fatal(err)
	}

	hits, err := repo.Search(ctx, "smith", []string{"name"})
	if err != nil || len(hits) != 1 || hits[0].Name != "Alice Smith" {
		t.Fatalf("search = %+v, %v", hits, err)
	}

	hits2, err := repo.Search(ctx, "novel", []string{"name", "bio"})
	if err != nil || len(hits2) != 1 || hits2[0].Name != "Bob Jones" {
		t.Fatalf("search bio = %+v, %v", hits2, err)
	}

	empty, err := repo.Search(ctx, "", []string{"name"})
	if err != nil || len(empty) != 0 {
		t.Errorf("empty query should return nothing: %v, %v", empty, err)
	}
}

func names(a []Author) []string {
	out := make([]string, len(a))
	for i, x := range a {
		out[i] = x.Name
	}
	return out
}

type badListField struct{ Author }

func (badListField) TableName() string    { return "bad_list_field" }
func (badListField) ListFields() []string { return []string{"Nmae"} }

type badSearchField struct{ Author }

func (badSearchField) TableName() string      { return "bad_search_field" }
func (badSearchField) SearchFields() []string { return []string{"Boi"} }

func TestUnknownListAndSearchFieldsAreRefused(t *testing.T) {
	for _, model := range []snippet.SnippetInterface{badListField{}, badSearchField{}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was registered", model.TableName())
				}
			}()
			snippet.RegisterSnippet(model)
		}()
	}
}
