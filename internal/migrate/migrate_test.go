package migrate_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/migrate"
	"gotail.org/internal/testutil"
)

// The lock is a transaction that waits, and a server may end one that waits for long.
func TestALongStartKeepsItsLock(t *testing.T) {
	db := testutil.NewTestDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite has no such limit")
	}
	if err := db.Exec("DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET idle_in_transaction_session_timeout = 100', current_database()); END $$").Error; err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxIdleConns(0) // a new connection has the limit
	if err := migrate.OneAtATime(db, func() error { time.Sleep(300 * time.Millisecond); return nil }); err != nil {
		t.Error(err)
	}
}

type event struct {
	ID    uint
	Day   time.Time  `gotail:"date"`
	Until *time.Time `gotail:"date,was=end"`
	Opens time.Time  `gotail:"was=start,time"`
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

type stockItem struct {
	ID      uint `gorm:"primarykey"`
	Name    string
	Price   float64
	InStock bool
}

type keptItem struct {
	ID      uint    `gorm:"primarykey"`
	Name    string  `gorm:"-:migration"`
	Price   float64 `gorm:"-:migration"`
	InStock bool    `gorm:"-:migration"`
	Picture *uint
}

func (stockItem) TableName() string { return "stock" }
func (keptItem) TableName() string  { return "stock" }

func TestATableThatWasThereBefore(t *testing.T) {
	const table = "CREATE TABLE stock (id integer primary key, name varchar(80) not null, price real not null check (price >= 0), in_stock boolean not null default true)"
	extras := []string{
		"CREATE INDEX stock_price ON stock (price)",
		"CREATE UNIQUE INDEX stock_name ON stock (lower(name))",
		"CREATE TRIGGER stock_log AFTER INSERT ON stock BEGIN UPDATE stock SET price = price; END",
	}
	for _, model := range []any{&stockItem{}, &keptItem{}} {
		db := testutil.NewTestDB(t)
		sqlite := db.Dialector.Name() == "sqlite"
		db.Exec(table)
		for _, sql := range extras {
			if sqlite || !strings.Contains(sql, "TRIGGER") {
				db.Exec(sql)
			}
		}
		if err := migrate.Tables(db, model); err != nil {
			t.Fatal(err)
		}
		for name, table := range map[string]string{"stock_price": "stock", "stock_name": "stock"} {
			if !db.Migrator().HasIndex(table, name) {
				t.Errorf("%T: the index %s is gone", model, name)
			}
		}
		if sqlite {
			var triggers int64
			if db.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'trigger'").Scan(&triggers); triggers != 1 {
				t.Errorf("%T: the trigger is gone", model)
			}
		}
		if _, kept := model.(*keptItem); kept {
			if err := db.Exec("INSERT INTO stock (id, name, price) VALUES (1, 'Hemp rope', -5)").Error; err == nil {
				t.Error("the table lost its check")
			}
			if err := db.Exec("INSERT INTO stock (id, name, price, picture) VALUES (1, 'Hemp rope', 5, 1)").Error; err != nil {
				t.Errorf("the default is gone, or the new column is missing: %v", err)
			}
		}
	}
}

type venueSeen struct {
	ID     uint
	Size   float64
	SeenAt time.Time
}

func (venueSeen) TableName() string { return "venues" }

// A view and a trigger of another table use one that SQLite can only change by replacing it.
func TestATableThatOthersUse(t *testing.T) {
	db := testutil.NewTestDB(t)
	run := func(statements ...string) {
		t.Helper()
		for _, sql := range statements {
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(sql, err)
			}
		}
	}
	run("CREATE TABLE venues (id integer PRIMARY KEY, name text, size integer, seen_at timestamp)", "CREATE TABLE visits (id integer PRIMARY KEY)",
		"INSERT INTO venues VALUES (1, 'Quay', 2, '2026-05-01 06:30:00')", "CREATE VIEW named AS SELECT id, name FROM venues WHERE name <> ''")
	want := 2.0
	if db.Dialector.Name() == "sqlite" {
		run("CREATE TRIGGER counted AFTER INSERT ON visits BEGIN UPDATE venues SET size = size + 1; END")
		want++
	}
	for range 2 {
		if err := migrate.Tables(db, &venueSeen{}); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO visits VALUES (1)", "ALTER TABLE venues RENAME TO places") // which the view follows
	var name string
	var size float64
	if err := db.Raw("SELECT named.name, places.size FROM named JOIN places USING (id)").Row().Scan(&name, &size); err != nil || name != "Quay" || size != want {
		t.Errorf("the venue is %s with a size of %v, %v", name, size, err)
	}
}

type venue struct {
	ID   uint
	Size int
}

type venueNow struct {
	ID   uint
	Size float64 // another type, so GORM replaces the table on SQLite
}

func (venue) TableName() string    { return "venues" }
func (venueNow) TableName() string { return "venues" }

// What was deleted may lie in the trash bin, and would come back under its old ID.
func TestAChangedTableNeverGivesAnIDAway(t *testing.T) {
	for _, stay := range []int{0, 2} {
		db := testutil.NewTestDB(t)
		if err := migrate.Tables(db, &venue{}); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(make([]venue, stay+1)).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Delete(&venue{}, stay+1).Error; err != nil {
			t.Fatal(err)
		}
		for range 2 { // the second start changes nothing
			if err := migrate.Tables(db, &venueNow{}); err != nil {
				t.Fatal(err)
			}
		}
		added := venueNow{Size: 1.5}
		if err := db.Create(&added).Error; err != nil {
			t.Fatal(err)
		}
		if want := uint(stay + 2); added.ID != want {
			t.Errorf("with %d other rows the new one has the ID %d, want %d", stay, added.ID, want)
		}
	}
}

type meeting struct {
	ID     uint
	Begins *string `gorm:"column:when"`
}

type meetingNow struct {
	ID     uint
	Begins *time.Time `gorm:"column:when"`
}

func (meeting) TableName() string    { return "meetings" }
func (meetingNow) TableName() string { return "meetings" }

// SQLite would keep such a text in the column, and then no page of the type could be read.
func TestAColumnWhoseOldValuesDoNotFit(t *testing.T) {
	db := testutil.NewTestDB(t)
	if err := migrate.Tables(db, &meeting{}); err != nil {
		t.Fatal(err)
	}
	for _, begins := range []string{"2026-03-14T19:30:00Z", "Saturday at eight"} {
		if err := db.Create(&meeting{Begins: &begins}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		err := migrate.Tables(db, &meetingNow{})
		if err == nil {
			t.Fatal("the text became a time")
		}
		for _, want := range []string{`"meetings"`, `"Saturday at eight"`, `gorm:"column:`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%v\ndoes not name %s", err, want)
			}
		}
	}
	db.Exec(`UPDATE meetings SET "when" = NULL WHERE id = 2`)
	if err := migrate.Tables(db, &meetingNow{}); err != nil {
		t.Fatal(err)
	}
	var kept meetingNow
	if err := db.First(&kept, 1).Error; err != nil || kept.Begins == nil || !kept.Begins.Equal(time.Date(2026, 3, 14, 19, 30, 0, 0, time.UTC)) {
		t.Errorf("the other one is %+v (%v)", kept, err)
	}
}

type (
	offer struct {
		ID     uint
		Text   string  `gorm:"size:200"`
		Price  float64 `gorm:"type:decimal(10,2)"`
		Weight float64
		Stars  int
	}
	offerWithAShortText struct {
		Text string `gorm:"size:20"`
	}
	offerWithAShortPrice struct {
		Price string `gorm:"size:5"`
	}
	offerWithFewDecimals struct {
		Price float64 `gorm:"type:decimal(10,1)"`
	}
	offerWithSmallPrices struct {
		Price float64 `gorm:"type:decimal(4,2)"`
	}
	offerInWholeNumbers struct{ Price int }
	offerInWholeKilos   struct{ Weight *int }
	offerWithASwitch    struct{ Stars bool }
	offerWithMoreRoom   struct {
		Text   string  `gorm:"size:300"`
		Price  float64 `gorm:"type:decimal(12,4)"`
		Weight float64 `gorm:"type:decimal(12,4)"`
		Stars  float64
	}
)

// PostgreSQL would cut the text and round the numbers without a word.
func TestATypeWithLessRoom(t *testing.T) {
	db := testutil.NewTestDB(t)
	start := func(model any) error { return migrate.Tables(db.Table("offers"), model) }
	if err := start(&offer{}); err != nil {
		t.Fatal(err)
	}
	was := offer{Text: "Fish and chips on the quay", Price: 9500.99, Weight: 0.125, Stars: 5}
	if err := db.Create(&was).Error; err != nil {
		t.Fatal(err)
	}
	isPostgres := db.Dialector.Name() == "postgres"
	for _, tc := range []struct {
		model      any
		value      string
		alsoSQLite bool // which has no sizes
	}{
		{&offerWithAShortText{}, "Fish and chips on the quay", false}, {&offerWithAShortPrice{}, "9500.99", false}, {&offerWithFewDecimals{}, "9500.99", false}, {&offerWithSmallPrices{}, "", false},
		{&offerInWholeNumbers{}, "9500.99", true}, {&offerInWholeKilos{}, "0.125", true}, {&offerWithASwitch{}, "5", true},
	} {
		if err := start(tc.model); (isPostgres || tc.alsoSQLite) && (err == nil || !strings.Contains(err.Error(), tc.value) || !strings.Contains(err.Error(), "does not fit")) {
			t.Errorf("%T: %v", tc.model, err)
		}
	}
	for _, model := range []any{&offerWithMoreRoom{}, &offer{}} { // and back
		if err := start(model); err != nil {
			t.Errorf("%T: %v", model, err)
		}
	}
	var now offer
	if err := db.First(&now).Error; err != nil || now != was {
		t.Errorf("the row is %+v now, %v", now, err)
	}
}

type shift struct {
	ID    uint
	Hours int `gorm:"type:integer check (hours > 0)"`
}

type oneAuthor struct {
	ID     uint
	Author uint
}

func (oneAuthor) TableName() string { return "stories" }

type manyAuthors struct {
	ID     uint
	Author json.RawMessage `gorm:"type:jsonb"`
}

func (manyAuthors) TableName() string { return "stories" }

func TestATypeThatNeverFitsSaysWhatToDo(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite takes any value in any column")
	}
	if err := migrate.Tables(db, &oneAuthor{}); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Tables(db, &manyAuthors{}); err == nil || !strings.Contains(err.Error(), `"stories" has another type now, and nothing in it can fit: give the field a new column`) {
		t.Errorf("a number that becomes a list gives %v", err)
	}
}

type (
	berth struct {
		ID         uint
		Name, Quay string
	}
	berthWithOwnName struct {
		Name string `gorm:"uniqueIndex"`
	}
	berthWithAUniqueName struct {
		Name string `gorm:"unique"`
	}
	berthWithAPlace struct {
		Name string `gorm:"uniqueIndex:place"`
		Quay string `gorm:"uniqueIndex:place"`
	}
	berthWithADepth struct {
		Depth int `gorm:"not null"`
	}
	berthWithADefaultDepth struct {
		Depth int `gorm:"not null;default:4"`
	}
	berthWithADay struct {
		Built time.Time `gorm:"not null"`
	}
	berthWithAFlag struct {
		Free bool `gorm:"not null"`
	}
	berthWithANote struct {
		Note string `gorm:"not null"`
	}
)

func TestRowsThatANewRuleDoesNotAllowAreNamed(t *testing.T) {
	db := testutil.NewTestDB(t)
	start := func(model any) error { return migrate.Tables(db.Table("berths"), model) }
	if err := start(&berth{}); err != nil {
		t.Fatal(err)
	}
	if err := start(&berthWithAPlace{}); err != nil {
		t.Errorf("a table without rows: %v", err)
	}
	if err := db.Exec("DROP INDEX place").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Exec("INSERT INTO berths (name, quay) VALUES ('A1', 'North')").Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		model any
		says  string
	}{
		{&berthWithOwnName{}, `"berths" has "A1" more than once in name, and that has to be unique now: `},
		{&berthWithAUniqueName{}, `"berths" has "A1" more than once in name, and that has to be unique now: `},
		{&berthWithAPlace{}, `"berths" has "A1", "North" more than once in name, quay, and that has to be unique now: `},
		{&berthWithADepth{}, `the column "depth" of "berths" is new and may not be empty, but there are rows without it: give it a default, such as gorm:"not null;default:0"`},
		{&berthWithADay{}, `there are rows without it: make it a *time.Time without "not null"`},
		{&berthWithAFlag{}, `there are rows without it: give it a default, such as gorm:"not null;default:false"`},
		{&berthWithANote{}, `there are rows without it: give it a default, such as gorm:"not null;default:''"`},
	} {
		if err := start(tc.model); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%T: %v", tc.model, err)
		}
	}
	if err := start(&berthWithADefaultDepth{}); err != nil {
		t.Errorf("with a default: %v", err)
	}
}

// What stands behind a type is no new type, or each start would read the column.
func TestAColumnWithARuleOfItsOwn(t *testing.T) {
	db := testutil.NewTestDB(t)
	for _, start := range []string{"first", "second"} {
		if err := migrate.Tables(db, &shift{}); err != nil {
			t.Errorf("the %s start: %v", start, err)
		}
	}
}

type notice struct {
	ID   uint
	Text string
}

type noticeOf[T streamfield.BlockList] struct {
	ID   uint
	Text streamfield.Schema[T]
}

type words struct{}

type numbers struct{}

func (notice) TableName() string          { return "notices" }
func (noticeOf[T]) TableName() string     { return "notices" }
func (words) Blocks() []streamfield.Block { return []streamfield.Block{blocks.TextBlock{}} }
func (numbers) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.IntegerBlock{}}
}

func noticesOf(t *testing.T, texts ...string) *gorm.DB {
	t.Helper()
	db := testutil.NewTestDB(t)
	if pool, err := db.DB(); err == nil && db.Dialector.Name() == "postgres" {
		pool.SetMaxIdleConns(0) // a program that starts again has new connections
	}
	if err := migrate.Tables(db, &notice{}); err != nil {
		t.Fatal(err)
	}
	for _, text := range texts {
		if err := db.Create(&notice{Text: text}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

type (
	recipeWithAText struct {
		ID   uint
		Tags string
	}
	recipeWithAList struct {
		ID   uint
		Tags []string `gorm:"serializer:json"`
	}
	recipeWithNumbers struct {
		ID   uint
		Tags []int `gorm:"serializer:json"`
	}
)

func (recipeWithAText) TableName() string   { return "recipes" }
func (recipeWithAList) TableName() string   { return "recipes" }
func (recipeWithNumbers) TableName() string { return "recipes" }

// For the database a list is a text, too, so it changes nothing, and every page with a value would be an error.
func TestATextThatBecomesAListHasToBeOne(t *testing.T) {
	db := testutil.NewTestDB(t)
	recipe := func(tags string) {
		t.Helper()
		if err := db.Create(&recipeWithAText{Tags: tags}).Error; err != nil {
			t.Fatal(err)
		}
	}
	refused := func(model any, want string) {
		t.Helper()
		if err := migrate.Tables(db, model); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%T: %v, want %q", model, err, want)
		}
	}
	refused(&recipeWithAText{}, "")
	recipe("{}") // from a map
	refused(&recipeWithAList{}, `and "{}" does not fit`)
	if err := db.Exec("DELETE FROM recipes").Error; err != nil {
		t.Fatal(err)
	}
	recipe("")
	refused(&recipeWithAList{}, "")
	recipe("blue, green")
	refused(&recipeWithAList{}, `the column "tags" of "recipes" is []string now, and "blue, green" does not fit: give the field a new column`)
	recipe(`["fish"]`)
	refused(&recipeWithAList{}, "") // it is a list, and one row has a mistake in it
	refused(&recipeWithNumbers{}, "is []int now")
}

func TestTextsBecomeBlocksAndGoBack(t *testing.T) {
	texts := []string{"Open today", "2026", "007", `"To be or not to be"`, "null", "true"}
	db := noticesOf(t, texts...)
	for _, round := range []string{"first", "second"} {
		if err := migrate.Tables(db, &noticeOf[words]{}); err != nil {
			t.Fatal(err)
		}
		var now []noticeOf[words]
		if err := db.Order("id").Find(&now).Error; err != nil {
			t.Fatal(err)
		}
		for i, n := range now {
			if want, _ := json.Marshal(texts[i]); len(n.Text.Blocks()) != 1 || string(testutil.ItemsOf(n.Text)[0].Value) != string(want) {
				t.Errorf("the %s time %s became %+v", round, want, n.Text.Blocks())
			}
		}
		if err := migrate.Tables(db, &notice{}); err != nil {
			t.Fatal(err)
		}
		var old []notice
		if err := db.Order("id").Find(&old).Error; err != nil {
			t.Fatal(err)
		}
		for i, n := range old {
			if n.Text != texts[i] {
				t.Errorf("the %s time %q came back as %q", round, texts[i], n.Text)
			}
		}
	}
}

// Editors have made blocks of a short text. The version from before must not cut them off, because the new one will come again.
func TestBlocksThatDoNotFitIntoTheTextFromBeforeStayWhole(t *testing.T) {
	type short struct {
		ID   uint
		Text string `gorm:"size:20"`
	}
	db := noticesOf(t, "Open today")
	if err := migrate.Tables(db.Table("notices"), &short{}); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Tables(db, &noticeOf[words]{}); err != nil {
		t.Fatal(err)
	}
	read := func() (now noticeOf[words]) {
		t.Helper()
		if err := db.First(&now).Error; err != nil {
			t.Fatal(err)
		}
		return now
	}
	before := read()
	if err := db.Save(&before).Error; err != nil { // until then it is the text
		t.Fatal(err)
	}
	before = read()
	err := migrate.Tables(db.Table("notices"), &short{})
	if db.Dialector.Name() == "postgres" && (err == nil || !strings.Contains(err.Error(), "does not fit")) {
		t.Errorf("the version from before starts, with %v", err)
	}
	if err := migrate.Tables(db, &noticeOf[words]{}); err != nil {
		t.Fatal(err)
	}
	if after := read(); !reflect.DeepEqual(after, before) {
		t.Errorf("the blocks were %+v, and are %+v", before, after)
	}
}

func TestATextThatNoBlockCanHold(t *testing.T) {
	db := noticesOf(t, "", "Open today")
	if err := migrate.Tables(db, &noticeOf[numbers]{}); err == nil || !strings.Contains(err.Error(), `"Open today" does not fit`) {
		t.Errorf("words among numbers: %v", err)
	}
	var kept notice
	if err := db.First(&kept, 2).Error; err != nil || kept.Text != "Open today" {
		t.Errorf("the text is %q now (%v)", kept.Text, err)
	}
	db.Delete(&notice{}, 2)
	if err := migrate.Tables(db, &noticeOf[numbers]{}); err != nil {
		t.Errorf("an empty text: %v", err)
	}
}

type bulletin struct {
	ID          uint
	Text, Until string
}

type bulletinNow struct {
	ID    uint
	Text  streamfield.Schema[words]
	Until int
	Shelf string `gorm:"not null"`
}

func (bulletin) TableName() string    { return "bulletins" }
func (bulletinNow) TableName() string { return "bulletins" }

// A change is refused after another field has got its new type.
func TestARefusedChangeLeavesTheOtherFieldsAlone(t *testing.T) {
	db := testutil.NewTestDB(t)
	if err := migrate.Tables(db, &bulletin{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&bulletin{Text: "Open today", Until: "Sunday"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, why := range []string{"a word is no number", "the new field has to have a value"} {
		if err := migrate.Tables(db, &bulletinNow{}); err == nil {
			t.Errorf("%s, and it started", why)
		}
		var kept bulletin
		if err := db.First(&kept).Error; err != nil || kept.Text != "Open today" {
			t.Errorf("%s: the text is %q now (%v)", why, kept.Text, err)
		}
		db.Exec("UPDATE bulletins SET until = '7'")
	}
}

func TestADateInATextIsOneOfTheServer(t *testing.T) {
	type stay struct {
		ID     uint
		Starts string
	}
	type stayNow struct {
		ID     uint
		Starts *time.Time
	}
	testutil.SetTimeZone(t, "New York", -5)
	db := testutil.NewTestDB(t)
	if err := migrate.Tables(db.Table("stays"), &stay{}); err != nil {
		t.Fatal(err)
	}
	texts := []string{"2027-05-01T08:30:00", "2027-05-01 08:30", "2027-05-01T08:30:00-05:00", "2027-05-01T13:30:00Z"}
	for _, text := range append(texts, "2027-05-01") {
		if err := db.Table("stays").Create(&stay{Starts: text}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrate.Tables(db.Table("stays"), &stayNow{}); err != nil {
			t.Fatal(err)
		}
	}
	var now []stayNow
	if err := db.Table("stays").Order("id").Find(&now).Error; err != nil {
		t.Fatal(err)
	}
	for i, s := range now[:len(texts)] {
		if want := time.Date(2027, 5, 1, 8, 30, 0, 0, time.Local); s.Starts == nil || !s.Starts.Equal(want) {
			t.Errorf("%s became %v", texts[i], s.Starts)
		}
	}
	if day := now[len(texts)].Starts; day == nil || !day.Equal(time.Date(2027, 5, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("the day became %v", day)
	}
}

// Nobody has ever written anything into the field.
func TestAnEmptyTextBecomesAnEmptyList(t *testing.T) {
	type noticeWithTags struct {
		ID   uint
		Text []string `gorm:"serializer:json;type:jsonb"`
	}
	db := noticesOf(t, "", "")
	for range 2 {
		if err := migrate.Tables(db.Table("notices"), &noticeWithTags{}); err != nil {
			t.Fatal(err)
		}
	}
	var now []noticeWithTags
	if err := db.Table("notices").Find(&now).Error; err != nil || len(now) != 2 || len(now[0].Text) != 0 {
		t.Errorf("%+v, %v", now, err)
	}
}
