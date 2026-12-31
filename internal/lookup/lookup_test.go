package lookup_test

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/internal/lookup"
	"gotail.org/internal/testutil"
)

type thing struct {
	ID   uint
	Name string
}

func TestFirst(t *testing.T) {
	db := testutil.NewTestDB(t, &thing{})
	db.Create(&[]thing{{Name: "b"}, {Name: "a"}})
	var printed bytes.Buffer
	db.Logger = logger.New(log.New(&printed, "", 0), logger.Config{LogLevel: logger.Error})

	var got thing
	if err := lookup.First(db, &got); err != nil || got.Name != "b" {
		t.Errorf("the first row is %+v, %v", got, err)
	}
	if err := lookup.First(db, &thing{}, 99); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a missing row gives %v", err)
	}
	if printed.Len() > 0 {
		t.Errorf("a missing row was logged: %s", &printed)
	}
	if err := lookup.First(db.Where("nonsense = 1"), &thing{}); err == nil || errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a broken query gives %v", err)
	}
	if !strings.Contains(printed.String(), "lookup_test.go") {
		t.Errorf("the log does not name the caller: %s", &printed)
	}
}

func TestPage(t *testing.T) {
	db := testutil.NewTestDB(t, &thing{})
	db.Create(&[]thing{{Name: "c"}, {Name: "a"}, {Name: "b"}})
	queries := 0
	if err := db.Callback().Query().After("*").Register("test:count", func(*gorm.DB) { queries++ }); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		limit, offset, queries int
		want                   string
	}{{0, 0, 1, "a b c"}, {2, 0, 2, "a b"}, {2, 2, 2, "c"}, {2, 4, 2, ""}} {
		var found []thing
		queries = 0
		total, err := lookup.Page(db.Model(&thing{}).Order("name"), screen.limit, screen.offset, &found)
		names := make([]string, len(found))
		for i, one := range found {
			names[i] = one.Name
		}
		if got := strings.Join(names, " "); err != nil || got != screen.want || total != 3 || queries != screen.queries {
			t.Errorf("%d rows after %d are %q, %d in all, with %d queries: %v", screen.limit, screen.offset, got, total, queries, err)
		}
	}
	if _, err := lookup.Page(db.Model(&thing{}).Where("nonsense = 1"), 2, 0, &[]thing{}); err == nil {
		t.Error("a broken query gives no error")
	}
}
