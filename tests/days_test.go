package tests

import (
	"context"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

type (
	feastBefore struct {
		Report
		Starts time.Time  `json:"starts" gotail:"date"`
		Ends   *time.Time `json:"ends" gotail:"date"`
	}
	feastNow struct {
		Report
		Starts time.Time  `json:"starts"`
		Ends   *time.Time `json:"ends"`
	}
)

// A day is midnight in UTC, and a date with a time is in the zone of the server.
func TestADayThatGetsATimeStaysTheSameDay(t *testing.T) {
	for _, zone := range []struct {
		name  string
		hours int
	}{{"Kyiv", 2}, {"New York", -5}} {
		t.Run(zone.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			testutil.SetTimeZone(t, zone.name, zone.hours)
			ctx, first := context.Background(), testutil.NewTestDB(t)
			// open is what a restart does. PostgreSQL has a time zone of its own for each connection, which must not matter.
			open := func() *gorm.DB {
				d, isPostgres := first.Dialector.(*postgres.Dialector)
				if !isPostgres {
					return first
				}
				db, err := gorm.Open(postgres.Open(d.Config.DSN+"&TimeZone=Asia/Tokyo"), &gorm.Config{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
				return db
			}
			day := func(n int) time.Time { return time.Date(2026, 5, n, 0, 0, 0, 0, time.UTC) }
			at := func(n, hour, minute int) time.Time { return time.Date(2026, 5, n, hour, minute, 0, 0, time.Local) }
			same := func(what string, got, want time.Time) {
				t.Helper()
				if !got.Equal(want) {
					t.Errorf("%s: %s, want %s", what, got, want)
				}
			}

			before, _ := versionOf(t, open(), &feastBefore{}, nil)
			ends := day(2)
			feast, gone, dateless := &feastBefore{Starts: day(1), Ends: &ends}, &feastBefore{Starts: day(5)}, &feastBefore{}
			for slug, p := range map[string]*feastBefore{"feast": feast, "gone": gone, "open": dateless} {
				before.publish(before.home, slug, p)
			}
			for p, n := range map[*feastBefore]int{feast: 3, gone: 6} {
				draft, err := before.Pages().GetDraft(ctx, p.ID)
				if err != nil {
					t.Fatal(err)
				}
				draft.(*feastBefore).Starts = day(n)
				if err := before.Pages().SavePage(ctx, draft); err != nil {
					t.Fatal(err)
				}
			}
			if err := before.Pages().DeletePage(ctx, &gone.BasePage, false); err != nil {
				t.Fatal(err)
			}

			db := open()
			now, _ := versionOf(t, db, &feastNow{}, nil)
			now, _ = versionOf(t, db, &feastNow{}, nil) // once is enough
			var p feastNow
			if err := db.First(&p, feast.ID).Error; err != nil || p.Ends == nil {
				t.Fatal(p.Ends, err)
			}
			same("the page starts", p.Starts, at(1, 0, 0))
			same("the page ends", *p.Ends, at(2, 0, 0))
			draft, err := now.Pages().GetDraft(ctx, feast.ID)
			if err != nil {
				t.Fatal(err)
			}
			same("the draft starts", draft.(*feastNow).Starts, at(3, 0, 0))
			var e trash.Entry
			if err := db.Take(&e).Error; err != nil {
				t.Fatal(err)
			}
			back, err := now.Pages().RestorePage(ctx, e.ID, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			var fromTrash feastNow
			if err := db.First(&fromTrash, back.Page.ID).Error; err != nil {
				t.Fatal(err)
			}
			same("from the trash bin", fromTrash.Starts, at(5, 0, 0))
			if draft, err = now.Pages().GetDraft(ctx, back.Page.ID); err != nil {
				t.Fatal(err)
			}
			same("its draft", draft.(*feastNow).Starts, at(6, 0, 0))
			var none feastNow
			if err := db.First(&none, dateless.ID).Error; err != nil || !none.Starts.IsZero() || none.Ends != nil {
				t.Errorf("a page without a day has %s and %v, %v", none.Starts, none.Ends, err)
			}

			// And back: neither an evening nor a night moves to another day.
			for id, starts := range map[uint]time.Time{feast.ID: at(1, 21, 0), back.Page.ID: at(1, 0, 30)} {
				if err := db.Model(&feastNow{}).Where("id = ?", id).Update("starts", starts).Error; err != nil {
					if err := db.Exec("UPDATE news_report SET starts = ? WHERE base_id = ?", starts, id).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			db = open()
			versionOf(t, db, &feastBefore{}, nil)
			for _, id := range []uint{feast.ID, back.Page.ID} {
				var p feastBefore
				if err := db.First(&p, id).Error; err != nil {
					t.Fatal(err)
				}
				same("a day again", p.Starts.UTC().Truncate(24*time.Hour), day(1))
			}
		})
	}
}
