package migrate_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/internal/migrate"
	"github.com/gotailhq/gotail/internal/testutil"
)

type event struct {
	ID    uint
	Day   time.Time  `gotail:"date"`
	Until *time.Time `gotail:"date"`
	Opens time.Time  `gotail:"time"`
	Seen  time.Time
}

func TestDatesAndTimesOfDayStayAsTyped(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if err := migrate.Tables(db, &event{}); err != nil {
		t.Fatal(err)
	}
	testutil.SetTimeZone(t, "west", -5)
	day, opens := time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 1, 9, 30, 0, 0, time.UTC)
	now := time.Now().Truncate(time.Second)
	if err := db.Create(&event{Day: day, Until: &day, Opens: opens, Seen: now}).Error; err != nil {
		t.Fatal(err)
	}
	testutil.SetTimeZone(t, "far west", -9)
	var got event
	if err := db.First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if d, u, o := got.Day.Format("2 Jan"), got.Until.Format("2 Jan"), got.Opens.Format("15:04"); d != "14 Mar" || u != "14 Mar" || o != "09:30" {
		t.Errorf("read back as %s, %s and %s", d, u, o)
	}
	if !got.Seen.Equal(now) {
		t.Errorf("another time moved from %v to %v", now, got.Seen)
	}
}

type sized struct {
	ID       uint
	Decimal  float64                 `gorm:"type:decimal(8,2);not null;default:0"`
	Numeric  float64                 `gorm:"type:numeric(8, 2)"`
	Whole    float64                 `gorm:"type:numeric(8)"`
	Precise  float64                 `gorm:"precision:10;scale:2"`
	Country  string                  `gorm:"type:char(2)"`
	Name     string                  `gorm:"type:varchar(50);default:none"`
	Doors    int                     `gorm:"size:16;default:4"`
	Sold     bool                    `gorm:"not null;default:false"`
	Unique   string                  `gorm:"uniqueIndex"`
	Embedded struct{ Price float64 } `gorm:"embedded"`
}

type changes struct {
	logger.Interface
	made []string
}

func (c *changes) LogMode(logger.LogLevel) logger.Interface { return c }

func (c *changes) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	if sql, _ := fc(); strings.HasPrefix(sql, "ALTER") || strings.HasPrefix(sql, "CREATE") {
		c.made = append(c.made, sql)
	}
}

func TestTablesAreLeftAloneTheSecondTime(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if err := migrate.Tables(db, &sized{}); err != nil {
		t.Fatal(err)
	}
	seen := &changes{Interface: logger.Discard}
	for _, again := range []*gorm.DB{db.Session(&gorm.Session{Logger: seen}), db.Session(&gorm.Session{Logger: seen}).Table("sizeds")} {
		if err := migrate.Tables(again, &sized{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen.made) > 0 {
		t.Errorf("the second time ran %q", seen.made)
	}
	want := sized{Decimal: 1.25, Numeric: 2.5, Whole: 3, Precise: 4.75, Country: "UA", Unique: "x"}
	if err := db.Create(&want).Error; err != nil {
		t.Fatal(err)
	}
	var got sized
	if err := db.First(&got).Error; err != nil || got.Decimal != 1.25 || got.Precise != 4.75 || got.Country != "UA" || got.Name != "none" || got.Doors != 4 {
		t.Errorf("read back %+v, %v", got, err)
	}
}

type copied struct {
	Number int64 `gorm:"primaryKey"`
	Name   string
}

func (copied) TableName() string { return "CopiedRows" }

func TestIDsAfterCopiedRows(t *testing.T) {
	db := testutil.NewTestDB(t)
	add := func(row copied) int64 {
		t.Helper()
		if err := migrate.Tables(db, &copied{}); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Number
	}
	add(copied{Number: 7, Name: "from another database"})
	if id := add(copied{Name: "new"}); id != 8 {
		t.Errorf("the next row has the id %d, want 8", id)
	}
	if err := db.Delete(&copied{}, 8).Error; err != nil {
		t.Fatal(err)
	}
	if id := add(copied{Name: "newer"}); db.Dialector.Name() == "postgres" && id != 9 {
		t.Errorf("the id of a deleted row was used again: %d", id)
	}
}
