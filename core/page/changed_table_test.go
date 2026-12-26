package page_test

import (
	"context"
	"testing"

	"gotail.org/core/page"
)

// Tour is embedded, so that both versions of the type have the same table.
type Tour struct{ page.BasePage }

func (Tour) ContentType() string          { return "test.Tour" }
func (Tour) AllowedParentTypes() []string { return nil }
func (Tour) AllowedChildTypes() []string  { return nil }
func (Tour) TemplatePath() string         { return "" }

type tourInMiles struct {
	Tour
	Miles int
}

type tourNow struct {
	Tour
	Miles float64
}

// SQLite replaces such a table by a copy, and with foreign keys a table takes along what belongs to it.
func TestAColumnWithAnotherTypeTakesNothingAlong(t *testing.T) {
	s, root := newTestStore(t)
	db := s.DB()
	page.RegisterPageType(&tourInMiles{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	p := &tourInMiles{Miles: 26}
	p.Title, p.Slug = "Harbour", "harbour"
	if err := s.CreatePage(context.Background(), root, p); err != nil {
		t.Fatal(err)
	}
	table := page.ExtrasTableName("test.Tour")
	for _, sql := range []string{
		"CREATE TABLE stops (id bigint PRIMARY KEY, tour_id bigint REFERENCES " + table + " (base_id) ON DELETE CASCADE)",
		"INSERT INTO stops SELECT 1, base_id FROM " + table,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	if db.Dialector.Name() == "sqlite" {
		db.Exec("PRAGMA foreign_keys = ON")
	}
	page.ResetPageTypes()
	page.RegisterPageType(&tourNow{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	var stops int64
	if err := db.Table("stops").Count(&stops).Error; err != nil || stops != 1 {
		t.Errorf("%d stops are left (%v)", stops, err)
	}
}
