package gotail

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/testutil"
)

type tableSnippet struct {
	ID    uint
	Table string `gorm:"-"`
}

func (s tableSnippet) TableName() string              { return s.Table }
func (tableSnippet) DisplayName() string              { return "Things" }
func (tableSnippet) ListFields() []string             { return []string{"ID"} }
func (tableSnippet) SearchFields() []string           { return nil }
func (tableSnippet) EditFields() []snippet.FieldGroup { return nil }
func (tableSnippet) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (tableSnippet) Defaults() map[string]any         { return nil }

type tableSetting struct{ ID uint }

func (tableSetting) TableName() string         { return "opening_hours" }
func (tableSetting) DisplayName() string       { return "Opening hours" }
func (tableSetting) Meta() setting.SettingMeta { return setting.SettingMeta{} }
func (tableSetting) Defaults() map[string]any  { return nil }

func TestATableHasOneKindOfContent(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&newCar{})
	t.Cleanup(func() { snippet.ResetSnippets(); setting.ResetSettings() })
	setting.RegisterSetting(&tableSetting{})
	for table, taken := range map[string]bool{"roles": true, "documents": true, "opening_hours": true, "cars_car_page": true, "authors": false} {
		snippet.ResetSnippets()
		snippet.RegisterSnippet(&tableSnippet{Table: table})
		err := checkTables()
		if (err != nil) != taken || taken && !strings.Contains(err.Error(), fmt.Sprintf("the table %q is used by", table)) {
			t.Errorf("a snippet in %s: %v", table, err)
		}
	}
}

func TestOwnTablesAreComplete(t *testing.T) {
	snippet.ResetSnippets()
	setting.ResetSettings()
	db := testutil.NewTestDB(t)
	start(t, db)
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	tables = slices.DeleteFunc(tables, func(name string) bool { return strings.HasPrefix(name, "sqlite_") })
	slices.Sort(tables)
	own := ownTables()
	slices.Sort(own)
	if !slices.Equal(tables, own) {
		t.Errorf("the database has %v\nand ownTables says %v", tables, own)
	}
}
