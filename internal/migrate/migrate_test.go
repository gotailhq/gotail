package migrate_test

import (
	"testing"
	"time"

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
