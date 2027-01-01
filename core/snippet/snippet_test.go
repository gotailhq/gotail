package snippet_test

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/snippet"
)

// Author is a fixture snippet model.
type Author struct {
	ID       uint   `gorm:"primarykey"`
	Name     string `gorm:"size:200"`
	Bio      string `gorm:"type:text"`
	IsActive bool   `gorm:"default:true"`
}

func (Author) TableName() string    { return "authors" }
func (Author) DisplayName() string  { return "Authors" }
func (Author) ListFields() []string { return []string{"Name", "Bio"} }
func (Author) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{
		{Title: "Profile", Fields: []string{"Name", "Bio", "IsActive"}},
	}
}

func (Author) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{Icon: "users"}
}
func (Author) Defaults() map[string]any { return map[string]any{"IsActive": true} }

func TestRegistry(t *testing.T) {
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&Author{})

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

func (brokenAuthor) TableName() string    { return "broken_authors" }
func (brokenAuthor) DisplayName() string  { return "Broken" }
func (brokenAuthor) ListFields() []string { return nil }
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

func (badDefaultUnknown) TableName() string    { return "bad_default_unknown" }
func (badDefaultUnknown) DisplayName() string  { return "Bad Default Unknown" }
func (badDefaultUnknown) ListFields() []string { return nil }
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

func (badDefaultHidden) TableName() string    { return "bad_default_hidden" }
func (badDefaultHidden) DisplayName() string  { return "Bad Default Hidden" }
func (badDefaultHidden) ListFields() []string { return nil }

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

func (badDefaultType) TableName() string    { return "bad_default_type" }
func (badDefaultType) DisplayName() string  { return "Bad Default Type" }
func (badDefaultType) ListFields() []string { return nil }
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

func (badDefaultOverflow) TableName() string    { return "bad_default_overflow" }
func (badDefaultOverflow) DisplayName() string  { return "Bad Default Overflow" }
func (badDefaultOverflow) ListFields() []string { return nil }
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

type badListField struct{ Author }

func (badListField) TableName() string    { return "bad_list_field" }
func (badListField) ListFields() []string { return []string{"Nmae"} }

func TestUnknownListFieldsAreRefused(t *testing.T) {
	for _, model := range []snippet.SnippetInterface{badListField{}} {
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

type filtered struct {
	Author
	filters []snippet.Filter
}

func (f filtered) Filters() []snippet.Filter { return f.filters }

func TestFiltersThatCannotWorkAreRefused(t *testing.T) {
	where := func(db *gorm.DB) *gorm.DB { return db }
	for want, filters := range map[string][]snippet.Filter{
		`a filter for the unknown field "Nmae"`:                   {{Field: "Nmae"}},
		`a filter for the field Bio, a string`:                    {{Field: "Bio"}},
		`the filter "" needs a Field, or else a Name and a Where`: {{}},
		`the filter "Late" needs a Field`:                         {{Name: "Late"}},
		`the filter "IsActive" needs a Field`:                     {{Field: "IsActive", Where: where}},
		`has the filter "isactive" twice`:                         {{Field: "IsActive"}, {Name: "Is active", Where: where}, {Name: "isactive", Where: where}},
	} {
		func() {
			snippet.ResetSnippets()
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, want) {
					t.Errorf("%v: %s, want %s", filters, said, want)
				}
			}()
			snippet.RegisterSnippet(filtered{filters: filters})
		}()
	}
	snippet.ResetSnippets()
}

type countryCode struct {
	Author
	ID string `gorm:"primaryKey"`
}

func TestRegistryNeedsANumberAsTheKey(t *testing.T) {
	snippet.ResetSnippets()
	defer func() {
		if message := fmt.Sprint(recover()); !strings.Contains(message, `"authors": countryCode needs a whole number as its primary key`) {
			t.Errorf("registering a text as the primary key: %v", message)
		}
	}()
	snippet.RegisterSnippet(countryCode{})
}

type Small struct {
	ID    uint `gorm:"primarykey"`
	Big   bool
	Name  string
	Place string
}

func (Small) TableName() string   { return "small" }
func (Small) DisplayName() string { return "Small" }

type wrong struct{ Small }

func (wrong) ListFields() string { return "Name" }

type onPointer struct{ Small }

func (*onPointer) ListFields() []string { return []string{"Place"} }

func TestTwoMethodsAreEnough(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	reg := snippet.RegisterSnippet(&Small{})
	if got := reg.ListFields(); len(got) != 1 || got[0] != "Name" {
		t.Errorf("the list shows %v, want the first text", got)
	}
	if reg.EditFields() != nil || reg.Defaults() != nil || reg.Meta != (snippet.SnippetMeta{}) {
		t.Errorf("the rest is not empty: %+v", reg)
	}
	for what, model := range map[string]snippet.SnippetInterface{"[]string": &wrong{}, "&snippet_test.onPointer{}": onPointer{}} {
		func() {
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, what) {
					t.Errorf("%T: %s, want a word about %s", model, said, what)
				}
			}()
			snippet.ResetSnippets()
			snippet.RegisterSnippet(model)
		}()
	}
}

type (
	zebra struct{ ID uint }
	ant   struct{ ID uint }
)

func (zebra) TableName() string   { return "zebras" }
func (zebra) DisplayName() string { return "Zebras" }
func (ant) TableName() string     { return "ants" }
func (ant) DisplayName() string   { return "Ants" }

func TestTypesKeepTheirOrder(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&zebra{})
	snippet.RegisterSnippet(&ant{})
	if all := snippet.AllSnippets(); len(all) != 2 || all[0].DisplayName != "Zebras" {
		t.Errorf("the order is %v first", all[0].DisplayName)
	}
}
