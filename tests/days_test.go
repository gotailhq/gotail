package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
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

type ferry struct {
	page.BasePage
	Leaves time.Time  `json:"leaves"`
	Day    time.Time  `json:"day" gotail:"date"`
	Boards *time.Time `json:"boards" gotail:"time"`
	Note   *string    `json:"note"`
}

func (ferry) ContentType() string          { return "news.Ferry" }
func (ferry) TemplatePath() string         { return "section.html" }
func (ferry) AllowedParentTypes() []string { return nil }
func (ferry) AllowedChildTypes() []string  { return nil }

// The database moves to a server in another part of the world, and takes its history along.
func TestAnOldVersionMeansTheSameMomentInAnotherTimeZone(t *testing.T) {
	testutil.SetTimeZone(t, "Kyiv", 2)
	p, env := trashEnv(t, gotail.Config{}, &ferry{})
	f := p.publish(p.home, "ferry", &ferry{Leaves: time.Now(), Day: time.Now()})
	path := fmt.Sprintf("pages/%d", f.ID)
	save := func(leaves, note string) {
		t.Helper()
		env.must(t, "PUT", path, fmt.Sprintf(`{"title":"Ferry","slug":"ferry","leaves":%q,"day":"2026-03-14","boards":"18:15","note":%q}`, leaves, note))
	}
	values := func() string {
		t.Helper()
		out := env.must(t, "GET", path, "")
		text := fmt.Sprint("by ", out["changed"] != nil)
		for _, field := range out["fields"].([]any) {
			if f := field.(map[string]any); slices.Contains([]any{"leaves", "day", "boards", "note"}, f["name"]) {
				text += fmt.Sprint(", ", f["value"])
			}
		}
		return text
	}
	restore := func(version any) {
		t.Helper()
		env.must(t, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, version), "")
	}
	save("2026-03-14T19:30:00", "First")
	save("2026-03-15T07:00:00", "Second")

	testutil.SetTimeZone(t, "New York", -5)
	if got, want := values(), "by true, 2026-03-15T00:00:00, 2026-03-14, 18:15, Second"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
	rows := env.must(t, "GET", path+"/revisions", "")["rows"].([]any)
	first := rows[1].(map[string]any)["id"]
	changes := fmt.Sprint(env.must(t, "GET", fmt.Sprintf("%s/revisions/diff?from=%v&to=current", path, first), "")["changes"])
	if want := "[map[label:Leaves new:2026-03-15 00:00:00 old:2026-03-14 12:30:00 status:changed] map[label:Note new:Second old:First status:changed]]"; changes != want {
		t.Errorf("since the first version %s, want %s", changes, want)
	}
	restore(first)
	if got, want := values(), "by true, 2026-03-14T12:30:00, 2026-03-14, 18:15, First"; got != want {
		t.Errorf("the restored page has %s, want %s", got, want)
	}

	// Versions from before GoTail wrote down the zone have the time of the server.
	if err := p.DB().Exec("UPDATE gotail_revisions SET data = "+map[string]string{"postgres": "CAST("}[p.DB().Name()]+"replace(CAST(data AS text), '+02:00', '')"+map[string]string{"postgres": " AS jsonb)"}[p.DB().Name()]+" WHERE id = ?", first).Error; err != nil {
		t.Fatal(err)
	}
	restore(first)
	if got, want := values(), "by true, 2026-03-14T19:30:00, 2026-03-14, 18:15, First"; got != want {
		t.Errorf("from an older version the page has %s, want %s", got, want)
	}
}

// reopen is what a restart does. PostgreSQL has a time zone of its own for each connection, which must not matter.
func reopen(t *testing.T, first *gorm.DB) *gorm.DB {
	t.Helper()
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
			open := func() *gorm.DB { return reopen(t, first) }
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
				draft, err := pagesOf(before).GetDraft(ctx, p.ID)
				if err != nil {
					t.Fatal(err)
				}
				draft.(*feastBefore).Starts = day(n)
				if err := pagesOf(before).SavePage(ctx, draft); err != nil {
					t.Fatal(err)
				}
			}
			if err := pagesOf(before).DeletePage(ctx, &gone.BasePage, false); err != nil {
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
			draft, err := pagesOf(now).GetDraft(ctx, feast.ID)
			if err != nil {
				t.Fatal(err)
			}
			same("the draft starts", draft.(*feastNow).Starts, at(3, 0, 0))
			var e trash.Entry
			if err := db.Take(&e).Error; err != nil {
				t.Fatal(err)
			}
			back, err := pagesOf(now).RestorePage(ctx, e.ID, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			var fromTrash feastNow
			if err := db.First(&fromTrash, back.Page.ID).Error; err != nil {
				t.Fatal(err)
			}
			same("from the trash bin", fromTrash.Starts, at(5, 0, 0))
			if draft, err = pagesOf(now).GetDraft(ctx, back.Page.ID); err != nil {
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

type (
	opensAt struct { // on a certain day
		Report
		Opens *time.Time `json:"opens"`
	}
	opensDaily struct {
		Report
		Opens *time.Time `json:"opens" gotail:"time"`
	}
)

// PostgreSQL would change the hours to those of its own time zone.
func TestATimeOfDayKeepsItsHours(t *testing.T) {
	for zone, hours := range map[string]int{"Kyiv": 2, "New York": -5} {
		t.Run(zone, func(t *testing.T) {
			t.Chdir(t.TempDir())
			testutil.SetTimeZone(t, zone, hours)
			ctx, first := context.Background(), testutil.NewTestDB(t)
			db := first
			version := func(p page.PageInterface) *project {
				t.Helper()
				db = reopen(t, first)
				now, _ := versionOf(t, db, p, nil)
				return now
			}
			at := func(hour, minute int) *time.Time { return new(time.Date(2026, 5, 1, hour, minute, 0, 0, time.Local)) }
			typed := func(hour, minute int) *time.Time { return new(time.Date(2000, 1, 1, hour, minute, 0, 0, time.UTC)) } // in a form
			before := version(&opensAt{})
			market, gone := &opensAt{Opens: at(8, 30)}, &opensAt{Opens: at(10, 15)}
			before.publish(before.home, "market", market)
			before.publish(before.home, "gone", gone)
			draft, err := pagesOf(before).GetDraft(ctx, market.ID)
			if err != nil {
				t.Fatal(err)
			}
			draft.(*opensAt).Opens = at(9, 45)
			if err := errors.Join(pagesOf(before).SavePage(ctx, draft), pagesOf(before).DeletePage(ctx, &gone.BasePage, false)); err != nil {
				t.Fatal(err)
			}
			same := func(what string, got *time.Time, want string) {
				t.Helper()
				if got == nil || got.Format("15:04") != want {
					t.Errorf("%s: %v, want %s", what, got, want)
				}
			}

			version(&opensDaily{})
			now := version(&opensDaily{}) // once is enough
			var daily opensDaily
			if err := db.First(&daily, market.ID).Error; err != nil {
				t.Fatal(err)
			}
			same("the page opens", daily.Opens, "08:30")
			if draft, err = pagesOf(now).GetDraft(ctx, market.ID); err != nil {
				t.Fatal(err)
			}
			same("its draft", draft.(*opensDaily).Opens, "09:45")
			var e trash.Entry
			if err := db.Take(&e).Error; err != nil {
				t.Fatal(err)
			}
			back, err := pagesOf(now).RestorePage(ctx, e.ID, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			var restored opensDaily
			if err := db.First(&restored, back.Page.ID).Error; err != nil {
				t.Fatal(err)
			}
			same("from the trash bin", restored.Opens, "10:15")

			before = version(&opensAt{}) // which is needed again
			var again opensAt
			if err := db.First(&again, market.ID).Error; err != nil || !again.Opens.Equal(*at(8, 30)) {
				t.Errorf("in the version from before it opens %v, %v", again.Opens, err)
			}

			// The same with nothing but times of day.
			if err := errors.Join(pagesOf(before).DeletePage(ctx, &again.BasePage, false), pagesOf(before).DeletePage(ctx, back.Page, false), db.Exec("DELETE FROM gotail_trash").Error); err != nil {
				t.Fatal(err)
			}
			now = version(&opensDaily{})
			stall := &opensDaily{Opens: typed(7, 45)}
			now.publish(now.home, "stall", stall)
			var fresh opensDaily
			if err := db.First(&fresh, stall.ID).Error; err != nil {
				t.Fatal(err)
			}
			same("a new one", fresh.Opens, "07:45")
			version(&opensAt{})
			version(&opensAt{})
			var dated opensAt
			if err := db.First(&dated, stall.ID).Error; err != nil || dated.Opens == nil {
				t.Fatal(dated.Opens, err)
			}
			same("with a date it opens", new(dated.Opens.Local()), "07:45")
		})
	}
}

type (
	shopAt struct {
		ID    uint
		Name  string     `json:"name"`
		Opens *time.Time `json:"opens"`
	}
	shopDaily struct {
		ID    uint
		Name  string     `json:"name"`
		Opens *time.Time `json:"opens" gotail:"time"`
	}
)

func (shopAt) TableName() string      { return "shops" }
func (shopAt) DisplayName() string    { return "Shops" }
func (shopDaily) TableName() string   { return "shops" }
func (shopDaily) DisplayName() string { return "Shops" }

// The new version of a project has a time of day in place of a date with a time. It is taken back after an hour.
func TestAnEntryKeepsItsHoursWhenAVersionIsTakenBack(t *testing.T) {
	for zone, hours := range map[string]int{"Kyiv": 2, "New York": -5} {
		t.Run(zone, func(t *testing.T) {
			defer snippet.ResetSnippets()
			t.Chdir(t.TempDir())
			testutil.SetTimeZone(t, zone, hours)
			first := testutil.NewTestDB(t)
			db := first
			at := func(hour, minute int) *time.Time { return new(time.Date(2026, 5, 1, hour, minute, 0, 0, time.Local)) }
			versionOf(t, db, &reportBefore{}, &shopAt{})
			if err := errors.Join(db.Create(&shopAt{ID: 1, Name: "Fish", Opens: at(8, 30)}).Error, db.Create(&shopAt{ID: 2, Name: "Bread", Opens: at(6, 45)}).Error); err != nil {
				t.Fatal(err)
			}
			db = reopen(t, first)
			versionOf(t, db, &reportBefore{}, &shopDaily{})
			var daily shopDaily
			if err := db.First(&daily, 1).Error; err != nil {
				t.Fatal(err)
			}
			if got := daily.Opens.Format("15:04"); got != "08:30" {
				t.Errorf("the new version shows %s", got)
			}
			db = reopen(t, first)
			versionOf(t, db, &reportBefore{}, &shopAt{})
			var again shopAt
			if err := db.First(&again, 1).Error; err != nil {
				t.Fatal(err)
			}
			if !again.Opens.Equal(*at(8, 30)) {
				t.Errorf("the version from before has %s, want 08:30", again.Opens.Local().Format("2006-01-02 15:04"))
			}
			// Somebody corrects the time in the version from before.
			again.Opens = at(9, 15)
			if err := errors.Join(db.Save(&again).Error, db.First(&again, 1).Error); err != nil {
				t.Fatal(err)
			}
			if !again.Opens.Equal(*at(9, 15)) {
				t.Errorf("somebody types 09:15, and it is %s", again.Opens.Local().Format("15:04"))
			}
		})
	}
}

// The table is from v0.1.2, and nobody has typed a time yet. The project gets the new GoTail, and later the field gets its date.
func TestAnEmptyTimeOfDayFromAnOlderVersion(t *testing.T) {
	defer snippet.ResetSnippets()
	t.Chdir(t.TempDir())
	testutil.SetTimeZone(t, "Kyiv", 2)
	first := testutil.NewTestDB(t)
	if first.Dialector.Name() != "postgres" {
		t.Skip("SQLite has the zone in every value")
	}
	if err := errors.Join(first.Exec("CREATE TABLE shops (id bigserial PRIMARY KEY, name text, opens timestamp)").Error, first.Exec("INSERT INTO shops (name) VALUES ('Fish')").Error); err != nil {
		t.Fatal(err)
	}
	versionOf(t, first, &reportBefore{}, &shopDaily{})
	db := reopen(t, first)
	versionOf(t, db, &reportBefore{}, &shopAt{})
	var shop shopAt
	typed := time.Date(2026, 5, 1, 8, 30, 0, 0, time.Local)
	if err := errors.Join(db.Model(&shopAt{ID: 1}).Update("opens", typed).Error, db.First(&shop, 1).Error); err != nil {
		t.Fatal(err)
	}
	if !shop.Opens.Equal(typed) {
		t.Errorf("somebody types 08:30, and it is %s", shop.Opens.Local().Format("15:04"))
	}
}

// good is in a table that another program has made. Nothing was ever deleted there.
type good struct {
	ID        uint
	Name      string `json:"name"`
	DeletedAt gorm.DeletedAt
}

func (good) TableName() string   { return "goods" }
func (good) DisplayName() string { return "Goods" }

func TestAnEmptyColumnOfAnotherProgramStaysAsItIs(t *testing.T) {
	defer snippet.ResetSnippets()
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite has the same type for all times")
	}
	for _, sql := range []string{"CREATE TABLE goods (id bigserial PRIMARY KEY, name text, deleted_at timestamp)", "INSERT INTO goods (name) VALUES ('Rope'), ('Net')",
		"CREATE VIEW for_sale AS SELECT id, name FROM goods WHERE deleted_at IS NULL"} { // with which PostgreSQL refuses another type
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	versionOf(t, db, &reportBefore{}, &good{})
	var goods []good
	if err := db.Find(&goods).Error; err != nil || len(goods) != 2 {
		t.Errorf("the entries are %+v, %v", goods, err)
	}
}

// Months with a time of day: some entries still have the day from before, others were typed in the form since. Then the field gets its date back.
func TestOldDaysBesideTypedTimes(t *testing.T) {
	for zone, hours := range map[string]int{"Kyiv": 2, "New York": -5} {
		t.Run(zone, func(t *testing.T) {
			defer snippet.ResetSnippets()
			t.Chdir(t.TempDir())
			testutil.SetTimeZone(t, zone, hours)
			first := testutil.NewTestDB(t)
			db := first
			at := func(hour, minute int) *time.Time { return new(time.Date(2026, 5, 1, hour, minute, 0, 0, time.Local)) }
			typed := func(hour, minute int) *time.Time { return new(time.Date(2000, 1, 1, hour, minute, 0, 0, time.UTC)) } // in a form
			v1, _ := versionOf(t, db, &opensAt{}, &shopAt{})
			old := &opensAt{Opens: at(8, 30)}
			v1.publish(v1.home, "old", old)
			if err := db.Create(&shopAt{ID: 1, Name: "old", Opens: at(8, 30)}).Error; err != nil {
				t.Fatal(err)
			}
			db = reopen(t, first)
			v2, _ := versionOf(t, db, &opensDaily{}, &shopDaily{})
			fresh := &opensDaily{Opens: typed(7, 45)}
			v2.publish(v2.home, "fresh", fresh)
			if err := db.Create(&shopDaily{ID: 2, Name: "fresh", Opens: typed(7, 45)}).Error; err != nil {
				t.Fatal(err)
			}
			db = reopen(t, first)
			versionOf(t, db, &opensAt{}, &shopAt{})
			show := func(what string, got *time.Time, want string) {
				t.Helper()
				if now := got.Local().Format("15:04"); now != want {
					t.Errorf("%s opens at %s, want %s", what, now, want)
				}
			}
			var pages [2]opensAt
			var shops [2]shopAt
			if err := errors.Join(db.First(&pages[0], old.ID).Error, db.First(&pages[1], fresh.ID).Error, db.First(&shops[0], 1).Error, db.First(&shops[1], 2).Error); err != nil {
				t.Fatal(err)
			}
			show("the old page", pages[0].Opens, "08:30")
			show("the fresh page", pages[1].Opens, "07:45")
			show("the old entry", shops[0].Opens, "08:30")
			show("the fresh entry", shops[1].Opens, "07:45")
		})
	}
}

// Nobody has published a time yet: one stands in a draft, and one in the trash bin. The new version is taken back after an hour.
func TestADraftKeepsItsHoursWhenAVersionIsTakenBack(t *testing.T) {
	for zone, hours := range map[string]int{"Kyiv": 2, "New York": -5} {
		t.Run(zone, func(t *testing.T) {
			t.Chdir(t.TempDir())
			testutil.SetTimeZone(t, zone, hours)
			ctx, first := t.Context(), testutil.NewTestDB(t)
			db := first
			at := func(hour, minute int) *time.Time { return new(time.Date(2026, 5, 1, hour, minute, 0, 0, time.Local)) }
			v1, _ := versionOf(t, db, &opensAt{}, nil)
			market, gone := &opensAt{}, &opensAt{Opens: at(10, 15)}
			v1.publish(v1.home, "market", market)
			v1.publish(v1.home, "gone", gone)
			draft, err := pagesOf(v1).GetDraft(ctx, market.ID)
			if err != nil {
				t.Fatal(err)
			}
			draft.(*opensAt).Opens = at(9, 45)
			if err := errors.Join(pagesOf(v1).SavePage(ctx, draft), pagesOf(v1).DeletePage(ctx, &gone.BasePage, false)); err != nil {
				t.Fatal(err)
			}
			db = reopen(t, first)
			versionOf(t, db, &opensDaily{}, nil)
			db = reopen(t, first)
			v1, _ = versionOf(t, db, &opensAt{}, nil)
			if draft, err = pagesOf(v1).GetDraft(ctx, market.ID); err != nil {
				t.Fatal(err)
			}
			if got := draft.(*opensAt).Opens; got == nil || !got.Equal(*at(9, 45)) {
				t.Errorf("the draft opens at %v, want 09:45", got)
			}
			var id uint
			if err := db.Raw("SELECT id FROM gotail_trash").Scan(&id).Error; err != nil {
				t.Fatal(err)
			}
			back, err := pagesOf(v1).RestorePage(ctx, id, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			var restored opensAt
			if err := db.First(&restored, back.Page.ID).Error; err != nil {
				t.Fatal(err)
			}
			if restored.Opens == nil || !restored.Opens.Equal(*at(10, 15)) {
				t.Errorf("from the trash bin it opens at %v, want 10:15", restored.Opens)
			}
		})
	}
}

// A page has a time of day. Somebody changes only its title, so the draft has the time as the database gives it. Then the field gets a date.
func TestADraftWithTheTimeFromTheDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	testutil.SetTimeZone(t, "Kyiv", 2)
	ctx, first := t.Context(), testutil.NewTestDB(t)
	db := reopen(t, first) // with TimeZone=Asia/Tokyo in its address
	v1, _ := versionOf(t, db, &opensDaily{}, nil)
	market := &opensDaily{Opens: new(time.Date(2000, 1, 1, 7, 45, 0, 0, time.UTC))}
	v1.publish(v1.home, "market", market)
	draft, err := pagesOf(v1).GetDraft(ctx, market.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft.GetBasePage().Title = "The market"
	if err := pagesOf(v1).SavePage(ctx, draft); err != nil {
		t.Fatal(err)
	}
	db = reopen(t, first)
	v2, _ := versionOf(t, db, &opensAt{}, nil)
	if draft, err = pagesOf(v2).GetDraft(ctx, market.ID); err != nil {
		t.Fatal(err)
	}
	if got := draft.(*opensAt).Opens; got == nil || got.Local().Format("15:04") != "07:45" {
		t.Errorf("the draft opens at %v, want 07:45", got.Local())
	}
	var online opensAt
	if err := db.First(&online, market.ID).Error; err != nil || online.Opens.Local().Format("15:04") != "07:45" {
		t.Errorf("the page opens at %v, %v, want 07:45", online.Opens, err)
	}
}
