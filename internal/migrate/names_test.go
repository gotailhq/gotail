package migrate_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/logs"
	"gotail.org/internal/migrate"
	"gotail.org/internal/testutil"
)

// Dish is embedded, so that every release has the same table.
type Dish struct{ ID uint }

func (Dish) TableName() string { return "dishes" }

// Card is embedded with a prefix.
type (
	Card    struct{ Note string }
	CardNow struct {
		Text string `gotail:"was=note"`
	}
)

type (
	withSummary struct {
		Dish
		Summary string `json:"summary"`
	}
	withTeaser struct {
		Dish
		Teaser string `json:"teaser" gotail:"was=summary"`
	}
	forgetful struct {
		Dish
		Teaser string `json:"teaser"`
	}
	withBoth struct {
		Dish
		Teaser  string `json:"teaser" gotail:"was=summary"`
		Summary string `json:"summary"`
	}
)

const (
	renamed   = "a field gets its new name"
	noOldName = "there is no column with its old name"
)

func TestColumnsGetNewNames(t *testing.T) {
	type release struct {
		model any
		want  string // what is in the table once it has started
		says  string // a part of what the log says, or nothing
		do    string // SQL that somebody runs then
	}
	filled := "INSERT INTO dishes (summary) VALUES ('Fog'), ('Rain')"
	for name, releases := range map[string][]release{
		"once is enough": {
			{withSummary{}, "", "", filled},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", renamed, ""},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", "", ""},
			{forgetful{}, "1 teaser=Fog, 2 teaser=Rain", "", ""},
		},
		"forgotten, and nobody has written anything since then": {
			{withSummary{}, "", "", filled},
			{forgetful{}, "1 summary=Fog, 2 summary=Rain", "", "UPDATE dishes SET teaser = '' WHERE id = 1"},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", renamed, ""},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", "", ""},
		},
		"forgotten, and somebody has": {
			{withSummary{}, "", "", filled},
			{forgetful{}, "1 summary=Fog, 2 summary=Rain", "", "UPDATE dishes SET teaser = 'Mist' WHERE id = 1"},
			{withTeaser{}, "1 summary=Fog teaser=Mist, 2 summary=Rain", "it has some already", "ALTER TABLE dishes DROP COLUMN teaser"},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", renamed, ""},
		},
		"the release before runs again": {
			{withSummary{}, "", "", filled},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", renamed, ""},
			{withSummary{}, "1 teaser=Fog, 2 teaser=Rain", "", ""},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", "", ""},
		},
		"the old name is in use again": {
			{withSummary{}, "", "", "INSERT INTO dishes (summary) VALUES ('')"},
			{withBoth{}, "1", renamed, "UPDATE dishes SET summary = 'Anew'"},
			{withBoth{}, "1 summary=Anew", "", ""}, // which is no text for the empty teaser
		},
		"a name that was never there": {
			{withSummary{}, "", "", filled},
			{struct {
				Dish
				Teaser string `gotail:"was=sumary"`
			}{}, "1 summary=Fog, 2 summary=Rain", noOldName, ""},
			{withTeaser{}, "1 teaser=Fog, 2 teaser=Rain", renamed, ""},
		},
		"one after the other": {
			{struct {
				Dish
				Kicker string
				Teaser string
			}{}, "", "", "INSERT INTO dishes (kicker, teaser) VALUES ('KICKER', 'TEASER')"},
			{struct {
				Dish
				Teaser string `gotail:"was=kicker"`
				Lead   string `gotail:"was=teaser"`
			}{}, "1 lead=TEASER teaser=KICKER", renamed, ""},
			{struct {
				Dish
				Teaser string `gotail:"was=kicker"`
				Lead   string `gotail:"was=teaser"`
			}{}, "1 lead=TEASER teaser=KICKER", "", ""},
		},
		"one after the other, but the second is new for this server": {
			{struct {
				Dish
				Kicker string
			}{}, "", "", "INSERT INTO dishes (kicker) VALUES ('KICKER')"},
			{struct {
				Dish
				Teaser string `gotail:"was=kicker"`
				Lead   string `gotail:"was=teaser"`
			}{}, "1 teaser=KICKER", noOldName, ""},
		},
		"one after the other, and the second was empty": {
			{struct {
				Dish
				Kicker string
				Teaser string
			}{}, "", "", "INSERT INTO dishes (kicker) VALUES ('KICKER')"},
			{struct {
				Dish
				Teaser string `gotail:"was=kicker"`
				Lead   string `gotail:"was=teaser"`
			}{}, "1 teaser=KICKER", renamed, ""},
		},
		"a struct with a prefix": {
			{struct {
				Dish
				Front Card `gorm:"embedded;embeddedPrefix:front_"`
				Back  Card `gorm:"embedded;embeddedPrefix:back_"`
			}{}, "", "", "INSERT INTO dishes (front_note, back_note) VALUES ('Fish', 'Chips')"},
			{struct {
				Dish
				Front CardNow `gorm:"embedded;embeddedPrefix:front_"`
				Back  CardNow `gorm:"embedded;embeddedPrefix:back_"`
			}{}, "1 back_text=Chips front_text=Fish", renamed, ""},
			{struct {
				Dish
				Note  string
				Front CardNow `gorm:"embedded;embeddedPrefix:front_"`
				Back  CardNow `gorm:"embedded;embeddedPrefix:back_"`
				Side  CardNow `gorm:"embedded;embeddedPrefix:side_"`
			}{}, "1 back_text=Chips front_text=Fish", noOldName, ""},
		},
		"a new struct with an old name": {
			{struct {
				Dish
				Note string
			}{}, "", "", "INSERT INTO dishes (note) VALUES ('Fish')"},
			{struct {
				Dish
				Note string
				CardNow
			}{}, "1 note=Fish", noOldName, ""},
		},
		"a column with a name of its own": {
			{struct {
				Dish
				Summary string `gorm:"column:short_text"`
			}{}, "", "", "INSERT INTO dishes (short_text) VALUES ('Fog')"},
			{struct {
				Dish
				Teaser string `gotail:"was=short_text"`
			}{}, "1 teaser=Fog", renamed, ""},
		},
		"with a default": {
			{struct {
				Dish
				Price float64 `gorm:"type:decimal(10,2);default:5"`
				Vegan *bool   `gorm:"default:true"`
			}{}, "", "", "INSERT INTO dishes (price, vegan) VALUES (7.5, false)"},
			{struct {
				Dish
				Cost  float64 `gorm:"type:decimal(10,2);default:5"`
				Green *bool   `gorm:"default:true"`
			}{}, "1 cost=5 green=1 price=7.5 vegan=0", "", ""},
			{struct {
				Dish
				Cost  float64 `gorm:"type:decimal(10,2);default:5" gotail:"was=price"`
				Green *bool   `gorm:"default:true" gotail:"was=vegan"`
			}{}, "1 cost=7.5 cost_before=5 green=0 green_before=1", renamed, ""},
		},
		"nothing but zeros": {
			{struct {
				Dish
				Price float64 `gorm:"type:decimal(10,2)"`
			}{}, "", "", "INSERT INTO dishes (price) VALUES (7.5)"},
			{struct {
				Dish
				Cost float64 `gorm:"type:decimal(10,2)"`
			}{}, "1 price=7.5", "", "UPDATE dishes SET cost = 0"},
			{struct {
				Dish
				Cost float64 `gorm:"type:decimal(10,2)" gotail:"was=price"`
			}{}, "1 cost=7.5 cost_before=0", renamed, ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			for i, r := range releases {
				said, err := startWith(db, r.model)
				if err != nil {
					t.Fatalf("release %d does not start: %v", i+1, err)
				}
				if got := dishes(t, db); got != r.want {
					t.Errorf("release %d has %s, want %s", i+1, got, r.want)
				}
				if r.says == "" && said != "" || !strings.Contains(said, r.says) {
					t.Errorf("release %d says %q, want %q", i+1, said, r.says)
				}
				if r.do != "" {
					if err := db.Exec(r.do).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

// startWith does for one model what a start of the program does, and returns what the log says.
func startWith(db *gorm.DB, model any) (said string, err error) {
	var out bytes.Buffer
	logs.UseDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer logs.UseDefault(nil)
	err = migrate.Model(db, model, func(*gorm.DB, migrate.Changes) error { return nil })
	return out.String(), err
}

// dishes shows what each row has, besides nothing.
func dishes(t *testing.T, db *gorm.DB) string {
	t.Helper()
	columns, err := db.Migrator().ColumnTypes("dishes")
	if err != nil {
		t.Fatal(err)
	}
	var names []string // PostgreSQL would remember the columns of a *
	for _, c := range columns {
		names = append(names, db.Statement.Quote(c.Name()))
	}
	var rows []map[string]any
	if err := db.Table("dishes").Select(names).Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, row := range rows {
		line := fmt.Sprint(row["id"])
		for _, name := range slices.Sorted(maps.Keys(row)) {
			value := fmt.Sprint(row[name])
			switch v := row[name].(type) {
			case bool: // SQLite has numbers
				value = map[bool]string{true: "1", false: "0"}[v]
			case string: // PostgreSQL has 7.50
				if strings.Contains(v, ".") {
					value = strings.TrimRight(strings.TrimRight(v, "0"), ".")
				}
			}
			if name != "id" && value != "" && value != "<nil>" {
				line += " " + name + "=" + value
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, ", ")
}

// An index is found by its name, and two entries must not get the same code because it has moved with another column.
func TestUniqueColumnsGetNewNames(t *testing.T) {
	for name, releases := range map[string][2]any{
		"unique": {struct {
			Dish
			Code string `gorm:"unique"`
		}{}, struct {
			Dish
			Number string `gorm:"unique" gotail:"was=code"`
			Code   string `gorm:"unique;default:random_code"`
		}{}},
		"an index": {struct {
			Dish
			Code string `gorm:"uniqueIndex"`
		}{}, struct {
			Dish
			Number string  `gorm:"uniqueIndex" gotail:"was=code"`
			Code   *string `gorm:"uniqueIndex"`
		}{}},
	} {
		t.Run(name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			for i, model := range releases {
				for range 2 {
					if _, err := startWith(db, model); err != nil {
						t.Fatalf("release %d: %v", i+1, err)
					}
				}
			}
			insert := "INSERT INTO dishes (number, code) VALUES (?, ?)"
			if err := db.Exec(insert, "1", "A").Error; err != nil {
				t.Fatal(err)
			}
			if db.Exec(insert, "2", "A").Error == nil {
				t.Error("two have the same code")
			}
			if err := db.Exec(insert, "3", "B").Error; err != nil {
				t.Error(err)
			}
		})
	}
}

// Two branches of a project use one database in turn, or two versions during an update, while nobody has filled the field in.
func TestTwoReleasesThatTakeTurns(t *testing.T) {
	db := testutil.NewTestDB(t)
	start := func(model any) {
		t.Helper()
		if _, err := startWith(db, model); err != nil {
			t.Fatal(err)
		}
	}
	start(withSummary{})
	if err := db.Exec("INSERT INTO dishes (summary) VALUES ('')").Error; err != nil {
		t.Fatal(err)
	}
	for range 12 {
		start(withTeaser{})
		start(withSummary{})
	}
	if columns, err := db.Migrator().ColumnTypes("dishes"); err != nil || len(columns) > 4 {
		t.Errorf("%d columns, %v", len(columns), err)
	}
	if err := db.Exec("UPDATE dishes SET summary = 'Fog'").Error; err != nil {
		t.Fatal(err)
	}
	start(withTeaser{})
	start(withSummary{})
	start(withTeaser{})
	if got := dishes(t, db); got != "1 teaser=Fog" {
		t.Error(got)
	}
}

func TestANameThatIsTooLongForPostgreSQL(t *testing.T) {
	for _, model := range []any{
		struct {
			Dish
			RegistrationDeadlineForInternationalParticipantsAndCompanions string
		}{},
		longTable{},
	} {
		db := testutil.NewTestDB(t)
		for range 2 {
			_, err := startWith(db, model)
			if db.Dialector.Name() != "postgres" {
				if err != nil {
					t.Error(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "too long for PostgreSQL, which keeps 63 bytes") {
				t.Errorf("%T: %v", model, err)
			}
		}
	}
}

type longTable struct{ ID uint }

func (longTable) TableName() string {
	return "registrations_for_international_participants_and_their_companions"
}

func TestOtherLettersInNames(t *testing.T) {
	db := testutil.NewTestDB(t)
	first := struct {
		Dish
		Größe string
		Price int
	}{}
	if _, err := startWith(db, first); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO dishes ("größe", price) VALUES ('large', 5)`).Error; err != nil {
		t.Fatal(err)
	}
	_, err := startWith(db, struct {
		Dish
		Größe string
		Price float64
	}{})
	if db.Dialector.Name() == "postgres" {
		if err != nil {
			t.Error(err)
		}
		return
	}
	const advice = `give the field Größe another one with gorm:"column:..." gotail:"was=größe"`
	if err == nil || !strings.Contains(err.Error(), advice) {
		t.Fatal(err)
	}
	if _, err := startWith(db, struct {
		Dish
		Größe string
		Until *time.Time
	}{}); err != nil {
		t.Fatal(err)
	}
	if _, err := startWith(db, struct {
		Dish
		Größe string
		Until *time.Time `gotail:"date"`
	}{}); err == nil || !strings.Contains(err.Error(), advice) {
		t.Fatal(err)
	}
	if _, err := startWith(db, struct {
		Dish
		Größe string `gorm:"column:groesse" gotail:"was=größe"`
		Price float64
	}{}); err != nil {
		t.Fatal(err)
	}
	if got := dishes(t, db); got != "1 groesse=large price=5" {
		t.Error(got)
	}
}

func TestAColumnThatTheProjectHasNamedGetsANewName(t *testing.T) {
	db := testutil.NewTestDB(t)
	if _, err := startWith(db, struct {
		Dish
		Price string `gorm:"column:Preis (EUR)"`
	}{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO dishes ("Preis (EUR)") VALUES ('5')`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := startWith(db, struct {
		Dish
		Price string `gotail:"was=Preis (EUR)"`
	}{}); err != nil {
		t.Fatal(err)
	}
	if got := dishes(t, db); got != "1 price=5" {
		t.Error(got)
	}
}
