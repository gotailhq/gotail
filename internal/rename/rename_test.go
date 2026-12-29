package rename

import (
	"testing"
	"time"

	"gotail.org/internal/migrate"
	"gotail.org/internal/stored"
)

// Somebody forgets the old name, the program runs, an editor writes a day into a draft, and then the tag with the old name is added.
func TestADayThatSomebodyHasWrittenAlreadyStays(t *testing.T) {
	was := time.Local
	defer func() { time.Local = was }()
	time.Local = time.FixedZone("New York", -5*60*60)
	changes := migrate.Changes{Fields: []migrate.Rename{{Was: "starts", Is: "day"}}, Days: []migrate.Day{{Column: "day", Was: "datetime", Is: "date"}}}
	before, day := time.Date(2026, 5, 2, 20, 0, 0, 0, time.Local), time.Date(2027, 3, 14, 0, 0, 0, 0, time.UTC)
	text := func(at time.Time) stored.Value {
		return stored.Value{Text: new(at.Format("2006-01-02 15:04:05.999999999-07:00"))}
	}
	for name, value := range map[string]func(time.Time) stored.Value{"a draft": func(at time.Time) stored.Value { return stored.Value{Time: &at} }, "the trash bin": text} {
		values := map[string]stored.Value{"starts": value(before), "day": value(day)}
		Columns(values, changes)
		if !values["day"].Equal(value(day)) {
			t.Errorf("%s has %v for 14 March", name, values["day"].Any())
		}
		values = map[string]stored.Value{"starts": value(before)}
		Columns(values, changes)
		if want := value(time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)); !values["day"].Equal(want) {
			t.Errorf("%s has %v for 2 May in the evening", name, values["day"].Any())
		}
	}
}
