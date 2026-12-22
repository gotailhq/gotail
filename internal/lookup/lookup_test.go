package lookup_test

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/testutil"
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
