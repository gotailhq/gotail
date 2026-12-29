package trash_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/internal/samejson"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

type parcel struct {
	ID      uint
	Label   []byte
	Name    string `gorm:"uniqueIndex" label:"Full name"`
	Order   int    // a word of SQL
	Weight  float64
	Price   string `gorm:"type:decimal(20,4)"`
	Fragile bool
	Sent    *time.Time
	Day     time.Time `gotail:"date"`
	Extra   *string   `gorm:"type:jsonb"`
	Key     string    `gorm:"type:uuid"`
	Nothing *int
}

func (parcel) TableName() string { return "parcels" }

func newDB(t *testing.T) *gorm.DB {
	return testutil.NewTestDB(t, &parcel{}, &trash.Entry{}, &versioning.Revision{})
}

func dump(t *testing.T, db *gorm.DB) (rows []map[string]any) {
	t.Helper()
	if err := db.Table("parcels").Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// putBack writes the only row of e, or all rows of its only table, and what goes with them.
func putBack(tx *gorm.DB, e *trash.Entry, model any, what string) error {
	return e.PutBack(tx, what, trash.Own{Table: e.Data[0], Model: model})
}

// throwAway puts all parcels into the trash.
func throwAway(t *testing.T, ctx context.Context, db *gorm.DB) *trash.Entry {
	t.Helper()
	rows, err := trash.Read(db.Table("parcels").Order("id"))
	if err != nil {
		t.Fatal(err)
	}
	e := &trash.Entry{Kind: "snippet:parcels", ObjectID: 1, Title: "Parcels", Data: []trash.Table{rows}}
	if err := errors.Join(trash.Put(ctx, db, e, true), db.Where("1 = 1").Delete(&parcel{}).Error); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestRowsComeBackAsTheyWere(t *testing.T) {
	db, ctx := newDB(t), context.Background()
	if err := db.Exec("ALTER TABLE parcels ADD COLUMN twice integer GENERATED ALWAYS AS (weight * 2) " + map[string]string{"postgres": "STORED"}[db.Dialector.Name()]).Error; err != nil {
		t.Fatal(err)
	}
	extra, sent := `{"b": [1, 2.50], "a": "“x”"}`, time.Date(2026, 3, 29, 1, 30, 0, 123456000, time.FixedZone("", 3600))
	long := time.Date(1880, 1, 1, 12, 0, 0, 0, time.FixedZone("LMT", 1172)) // an offset with seconds
	for _, p := range []parcel{
		{Name: "full", Label: []byte{0, 255, 10}, Order: -1, Weight: 0.1, Price: "12345678901234.5000", Fragile: true, Sent: &sent, Day: sent, Extra: &extra, Key: "7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4d"},
		{Name: "empty?", Label: []byte{}, Price: "0", Sent: &long, Key: "7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4e"},
	} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	before := dump(t, db)
	e := throwAway(t, ctx, db)
	if left := dump(t, db); len(left) != 0 {
		t.Fatalf("these are left: %v", left)
	}
	taken, err := trash.Take(db, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := putBack(db, taken, &parcel{}, "parcel"); err != nil {
		t.Fatal(err)
	}
	after := dump(t, db)
	for i := range before {
		for column, was := range before[i] {
			is := after[i][column]
			if a, ok := was.(time.Time); ok && a.Equal(is.(time.Time)) {
				continue
			}
			if !reflect.DeepEqual(is, was) {
				t.Errorf("%s of parcel %d was %#v and is %#v", column, i+1, was, is)
			}
		}
	}
}

// Every column is a case of its own: the value must be the same text before and after.
func TestEveryKindOfValueSurvives(t *testing.T) {
	db, ctx := testutil.NewTestDB(t, &trash.Entry{}, &versioning.Revision{}), context.Background()
	pg := db.Dialector.Name() == "postgres"
	cases := [][3]string{ // name, type, value as SQL
		{"big", "bigint", "9007199254740993"},
		{"least", "bigint", "-9223372036854775808"},
		{"empty text", "text", "''"},
		{"null", "text", "NULL"},
		{"long float", "double precision", "0.1234567890123456789"},
		{"minus zero", "double precision", "-0.0"},
		{"default", "text DEFAULT 'x'", "NULL"},
	}
	show := "quote(v) || ' ' || typeof(v)"
	if pg {
		show = "coalesce(v::text, 'NULL')"
		for _, q := range []string{"CREATE TYPE mood AS ENUM ('sad', 'ok')", "CREATE TYPE pair AS (a int, b text)", "CREATE DOMAIN positive AS int CHECK (VALUE > 0)"} {
			if err := db.Exec(q).Error; err != nil {
				t.Fatal(err)
			}
		}
		cases = append(cases, [][3]string{
			{"numeric", "numeric", "123456789012345678901234567890.123456789012345678900"},
			{"numeric nan", "numeric", "'NaN'"},
			{"float nan", "double precision", "'NaN'"},
			{"float infinity", "double precision", "'-Infinity'"},
			{"real", "real", "0.1"},
			{"real nan", "real", "'NaN'"},
			{"int array", "int[]", "'{1,NULL,3}'"},
			{"empty array", "int[]", "'{}'"},
			{"text array", "text[]", `'{"a,b","c\"d",NULL,"NULL",""}'`},
			{"int matrix", "int[]", "'{{1,2},{3,4}}'"},
			{"numeric array", "numeric[]", "'{1.50,2.000}'"},
			{"uuid array", "uuid[]", "'{7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4d}'"},
			{"timestamptz array", "timestamptz[]", "'{2026-01-01 10:00:00.123456+00}'"},
			{"bytea array", "bytea[]", `ARRAY['\x00ff'::bytea]`},
			{"jsonb array", "jsonb[]", `ARRAY['{"a":1}'::jsonb]`},
			{"json", "json", `'{"b" :  1.50, "a": 90071992547409931234, "b": 2}'`},
			{"jsonb", "jsonb", `'{"b" :  1.50, "a": 90071992547409931234}'`},
			{"json null", "jsonb", "'null'"},
			{"json string", "jsonb", `'"x"'`},
			{"bytea", "bytea", `'\x00ff10'`},
			{"empty bytea", "bytea", `'\x'`},
			{"enum", "mood", "'ok'"},
			{"enum array", "mood[]", "'{ok,sad}'"},
			{"composite", "pair", "ROW(1, 'x,y')"},
			{"domain", "positive", "5"},
			{"interval", "interval", "'1 year 2 mons 3 days 04:05:06.789'"},
			{"time", "time", "'04:05:06.789'"},
			{"timetz", "timetz", "'04:05:06.789+02'"},
			{"date", "date", "'2026-03-29'"},
			{"date bc", "date", "'0044-03-15 BC'"},
			{"date far", "date", "'12026-03-29'"},
			{"date infinity", "date", "'infinity'"},
			{"timestamp", "timestamp", "'2026-03-29 02:30:00.123456'"},
			{"timestamp infinity", "timestamp", "'-infinity'"},
			{"timestamptz", "timestamptz", "'2026-03-29 02:30:00.123456+02'"},
			{"timestamptz infinity", "timestamptz", "'infinity'"},
			{"inet", "inet", "'10.0.0.1/8'"},
			{"cidr", "cidr", "'10.0.0.0/8'"},
			{"macaddr", "macaddr", "'08:00:2b:01:02:03'"},
			{"point", "point", "'(1.5,2)'"},
			{"int4range", "int4range", "'[1,5)'"},
			{"tstzrange", "tstzrange", "'[2026-01-01 00:00+00,)'"},
			{"tsvector", "tsvector", "to_tsvector('simple', 'the fat cat')"},
			{"bit", "bit varying", "B'10101'"},
			{"money", "money", "'12.34'"},
			{"char", "char(5)", "'ab'"},
			{"xml", "xml", "'<a>1</a>'"},
			{"oid", "oid", "4000000000"},
			{"smallint", "smallint", "-5"},
			{"bool", "boolean", "true"},
			{"quoted text", "text", `E'a\nb\\c "x"  ? $1 @name'`},
			{"hidden default", "int DEFAULT 5", "NULL"},
		}...)
	} else {
		cases = append(cases, [][3]string{
			{"broken text", "text", "CAST(X'61FF62' AS TEXT)"},
			{"blob", "blob", "X'00FF'"},
			{"empty blob", "blob", "X''"},
			{"blob in text", "text", "X'00FF'"},
			{"now", "datetime", "'2026-01-01 10:00:00'"},
			{"time T", "datetime", "'2026-01-01T10:00:00Z'"},
			{"time zone", "datetime", "'2026-01-01 10:00:00.123456789+02:00'"},
			{"day", "date", "'2026-01-01'"},
			{"unix", "datetime", "1767261600"},
			{"timestamp unix", "timestamp", "1767261600"},
			{"not a time", "datetime", "'soon'"},
			{"decimal", "decimal(10,2)", "'12.50'"},
			{"whole decimal", "decimal(10,2)", "12"},
			{"bool", "boolean", "true"},
			{"bool 2", "boolean", "2"},
			{"text in int", "integer", "'abc'"},
			{"json", "json", `'{"a": 1.50}'`},
			{"infinity", "real", "9e999"},
			{"real 1", "real", "1.0"},
			{"int in real", "numeric", "1.0"},
			{"question", "text", "'? $1 @name'"},
		}...)
	}
	for i, c := range cases {
		t.Run(c[0], func(t *testing.T) {
			things := fmt.Sprint("things", i) // PostgreSQL remembers the types of a table
			for _, q := range []string{"CREATE TABLE " + things + " (id integer primary key, v " + c[1] + ")", "INSERT INTO " + things + " (id, v) VALUES (1, " + c[2] + ")"} {
				if err := db.Exec(q).Error; err != nil {
					t.Fatalf("preparing: %v", err)
				}
			}
			read := func() (s string) {
				if err := db.Raw("SELECT " + show + " FROM " + things).Row().Scan(&s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := read()
			rows, err := trash.Read(db.Table(things))
			if err != nil {
				t.Fatalf("cannot be deleted: %v", err)
			}
			e := &trash.Entry{Kind: "snippet:things", ObjectID: 1, Title: "x", Data: []trash.Table{rows}}
			if err := trash.Put(ctx, db, e, true); err != nil {
				t.Fatalf("cannot be deleted: %v", err)
			}
			if err := db.Exec("DELETE FROM " + things).Error; err != nil {
				t.Fatal(err)
			}
			taken, err := trash.Take(db, e.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := putBack(db, taken, nil, "thing"); err != nil {
				t.Fatalf("cannot be restored: %v", err)
			}
			if after := read(); after != before {
				t.Errorf("was %q, is %q", before, after)
			}
		})
	}
}

func TestAColumnThatIsGoneIsLeftOut(t *testing.T) {
	db, ctx := newDB(t), context.Background()
	if err := db.Create(&parcel{Name: "a", Price: "1", Order: 5, Key: "7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4d"}).Error; err != nil {
		t.Fatal(err)
	}
	e := throwAway(t, ctx, db)
	if err := db.Exec("ALTER TABLE parcels DROP COLUMN fragile").Error; err != nil {
		t.Fatal(err)
	}
	if err := putBack(db, e, nil, "parcel"); err != nil {
		t.Fatal(err)
	}
	if rows := dump(t, db); len(rows) != 1 || fmt.Sprint(rows[0]["order"]) != "5" {
		t.Errorf("the rows are %v", rows)
	}
	if err := db.Migrator().DropTable("parcels"); err != nil {
		t.Fatal(err)
	}
	if err := putBack(db, e, nil, "parcel"); err == nil || err.Error() != "The table parcels is not there any more, so this cannot be restored." {
		t.Errorf("without the table: %v", err)
	}
}

// The rows of a type whose field got another type while they were in the trash.
func TestAColumnWithAnotherTypeByNow(t *testing.T) {
	type stream = streamfield.Schema[oneBlock]
	for _, tc := range []struct {
		name          string
		before, after any
		value, want   string // in the column, and "" if it does not fit
	}{
		{"a text becomes blocks", "text", stream{}, `A <b> & "c"`, `"A \u003cb\u003e \u0026 \"c\""`},
		{"a number in a text becomes blocks", "text", stream{}, "2026", `"2026"`},
		{"blocks in a text become blocks", "text", stream{}, `{"items": []}`, `{"items": []}`},
		{"a text in quotes from blocks stays one", stream{}, stream{}, `"Fog"`, `"Fog"`},
		{"blocks become a text again", stream{}, "text", `"Fog"`, "Fog"},
		{"a text becomes a number", "text", 0, "8", "8"},
		{"a text that is no number", "text", 0, "Saturday", ""},
		{"a price becomes a whole number", price{}, 0, "3", "3"},
		{"cents get lost", price{}, 0, "3.75", ""},
		{"a price becomes a text", price{}, "text", "3.75", "3.75"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, ctx := newDB(t), context.Background()
			things := "typed_" + strings.ReplaceAll(tc.name, " ", "_") // PostgreSQL remembers the types of a table
			modelOf := func(value any) any {
				return reflect.New(reflect.StructOf([]reflect.StructField{
					{Name: "ID", Type: reflect.TypeFor[uint]()}, {Name: "Value", Type: reflect.TypeOf(value)},
				})).Interface()
			}
			if err := db.Table(things).AutoMigrate(modelOf(tc.before)); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO "+things+" (id, value) VALUES (1, ?)", tc.value).Error; err != nil {
				t.Fatal(err)
			}
			rows, err := trash.Read(db.Table(things))
			if err != nil {
				t.Fatal(err)
			}
			e := &trash.Entry{Kind: "snippet:things", ObjectID: 1, Title: "x", Data: []trash.Table{rows}}
			if err := errors.Join(trash.Put(ctx, db, e, true), db.Migrator().DropTable(things), db.Table(things).AutoMigrate(modelOf(tc.after))); err != nil {
				t.Fatal(err)
			}
			if e, err = trash.Find(db, e.ID); err != nil {
				t.Fatal(err)
			}
			err = putBack(db, e, modelOf(tc.after), "thing")
			var got []string
			if err := db.Raw("SELECT CAST(value AS text) FROM " + things).Scan(&got).Error; err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if err == nil || !strings.HasPrefix(err.Error(), "This cannot be restored: one of its fields has another type now") || len(got) != 0 {
					t.Errorf("the answer is %v, and the table has %q", err, got)
				}
				return
			}
			if err != nil || len(got) != 1 || !sameJSON(got[0], tc.want) {
				t.Errorf("%q came back as %q, %v, want %q", tc.value, got, err, tc.want)
			}
		})
	}
}

type price struct{ float64 }

func (price) GormDataType() string { return "decimal(10,2)" }

type oneBlock struct{}

func (oneBlock) Blocks() []streamfield.Block { return []streamfield.Block{blocks.TextBlock{}} }

func sameJSON(a, b string) bool {
	one, errOne := samejson.Canonical([]byte(a))
	other, errOther := samejson.Canonical([]byte(b))
	return a == b || errors.Join(errOne, errOther) == nil && string(one) == string(other)
}

func TestAValueThatIsTakenHasItsName(t *testing.T) {
	db, ctx := newDB(t), context.Background()
	p := parcel{Name: "a", Price: "1", Key: "7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4d"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	e := throwAway(t, ctx, db)
	p.ID = 0
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	if p.ID == 1 {
		t.Error("a new row has the ID of the deleted one")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		err := putBack(tx, e, &parcel{}, "parcel")
		if err == nil || err.Error() != "Full name “a” is already taken by another parcel." {
			t.Errorf("the error is %v", err)
		}
		return tx.Create(&parcel{Name: "b", Price: "1", Key: "7f1b9f0e-3c43-4b5e-9d1f-0a3c1a2b3c4e"}).Error
	})
	if err != nil {
		t.Errorf("the transaction cannot go on: %v", err)
	}
	if err := e.Data[0].WriteFree(db); err != nil || len(dump(t, db)) != 2 {
		t.Errorf("a row whose place is taken: %v, %v", err, dump(t, db))
	}
}

// Many things are deleted in portions, and most of what is about them is in entries of its own.
func TestManyRowsThatWereReferredTo(t *testing.T) {
	db, ctx := newDB(t), context.Background()
	if db.Dialector.Name() == "sqlite" {
		if pool, err := db.DB(); err == nil {
			pool.SetMaxOpenConns(1)
		}
		db.Exec("PRAGMA foreign_keys = ON")
	}
	const many = 2*trash.Portion + 50
	parcels := make([]parcel, many)
	for i := range parcels {
		parcels[i] = parcel{Name: fmt.Sprint(i), Price: "1", Key: fmt.Sprintf("7f1b9f0e-3c43-4b5e-9d1f-%012d", i)}
	}
	if err := errors.Join(db.Create(&parcels).Error,
		db.Exec("CREATE TABLE stamps (id integer PRIMARY KEY, parcel_id integer REFERENCES parcels (id) ON DELETE SET NULL)").Error,
		db.Exec("INSERT INTO stamps SELECT id, id FROM parcels UNION SELECT id + 1000, id FROM parcels").Error); err != nil {
		t.Fatal(err)
	}
	e := throwAway(t, ctx, db)
	refer := func(want int64) {
		t.Helper()
		var n int64
		if err := db.Table("stamps").Where("parcel_id = id % 1000").Count(&n).Error; err != nil || n != want {
			t.Errorf("%d stamps refer to their parcel, want %d, %v", n, want, err)
		}
	}
	refer(0)
	if err := db.Transaction(func(tx *gorm.DB) error {
		taken, err := trash.Take(tx, e.ID)
		if err != nil {
			return err
		}
		if err := errors.Join(taken.Data[0].Try(tx, nil), taken.TakeRest(tx, func([]trash.Table) error { return nil })); err != nil {
			return err
		}
		return taken.PutBack(tx, "parcel")
	}); err != nil {
		t.Fatal(err)
	}
	refer(2 * many)
}

func TestTheTrashKnowsWhoDeleted(t *testing.T) {
	db := newDB(t)
	ctx := auth.WithSession(context.Background(), &auth.Session{UserID: 7})
	if e, err := trash.Find(db, throwAway(t, ctx, db).ID); err != nil || e.DeletedBy != 7 || time.Since(e.DeletedAt) > time.Minute {
		t.Errorf("the trash has %+v, %v", e, err)
	}
}

func TestEmptyingTakesFilesAndHistoryAlong(t *testing.T) {
	db, ctx := newDB(t), context.Background()
	revisions := versioning.NewStore(db)
	for i, kind := range []string{trash.Image, "snippet:parcels", "snippet:authors", trash.Document, trash.File} { // the last one is no thing
		id := uint(i + 1)
		if err := trash.Put(ctx, db, &trash.Entry{Kind: kind, ObjectID: id, Title: kind, File: "trash/" + kind, Data: []trash.Table{{Name: "parcels"}}}, true); err != nil {
			t.Fatal(err)
		}
		if _, err := revisions.CreateRevision(ctx, kind, id, "x", 1, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	var deleted []string
	remove := func(_ context.Context, id uint) error {
		e, err := trash.Find(db, id)
		if err != nil || e.File == "trash/image" {
			return errors.New("disk is stuck")
		}
		deleted = append(deleted, e.File)
		return nil
	}
	n, err := trash.Empty(ctx, db, remove, func(q *gorm.DB) *gorm.DB { return q.Where("kind <> ?", "snippet:authors") })
	if n != 2 || err == nil || !strings.Contains(err.Error(), "stuck") || !slices.Equal(deleted, []string{"trash/snippet:parcels", "trash/document"}) {
		t.Errorf("%d entries are gone with the files %q, %v", n, deleted, err)
	}
	var left, histories []string
	if err := errors.Join(db.Model(&trash.Entry{}).Order("id").Pluck("kind", &left).Error, db.Model(&versioning.Revision{}).Order("id").Pluck("content_type", &histories).Error); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, []string{"image", "snippet:authors", "file"}) || slices.Contains(histories, "snippet:parcels") || !slices.Contains(histories, "snippet:authors") {
		t.Errorf("left are %q, and the histories of %q", left, histories)
	}
}

// A type can get a rule while the only entry that breaks it is in the trash bin.
func TestARowThatANewRuleDoesNotAllowSaysSo(t *testing.T) {
	type before struct {
		ID    uint
		Owner *string
		Depth int
	}
	type withAnOwner struct {
		ID    uint
		Owner string `gorm:"not null"`
		Depth int
	}
	type withADepth struct {
		ID    uint
		Owner *string
		Depth int `gorm:"check:deep,depth > 5"`
	}
	for name, now := range map[string]any{"owner": &withAnOwner{}, "depth": &withADepth{}} {
		db, berths := newDB(t), "berths_"+name
		if err := errors.Join(db.Table(berths).AutoMigrate(&before{}), db.Exec("INSERT INTO "+berths+" (id, depth) VALUES (1, 3)").Error); err != nil {
			t.Fatal(err)
		}
		rows, err := trash.Read(db.Table(berths))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(db.Migrator().DropTable(berths), db.Table(berths).AutoMigrate(now)); err != nil {
			t.Fatal(err)
		}
		if err := putBack(db, &trash.Entry{Data: []trash.Table{rows}}, now, "berth"); err == nil || err.Error() != "This cannot be restored: one of its fields has a new rule, and the old value breaks it." {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type (
	maker struct {
		ID uint
	}
	crate struct {
		ID        uint
		MakerID   *uint
		MakerCode *string
		ShelfID   *uint
	}
)

func (c crate) String() string {
	c.ID = 0
	text, _ := json.Marshal(c)
	return string(text)
}

// newCrates makes a crate that refers to something in one of its columns, and another one with another maker.
func newCrates(t *testing.T, column string) *gorm.DB {
	db := newDB(t)
	if db.Dialector.Name() == "sqlite" {
		if pool, err := db.DB(); err == nil {
			pool.SetMaxOpenConns(1)
		}
		db.Exec("PRAGMA foreign_keys = ON")
	}
	columns := map[string]string{"maker_id": "integer", "maker_code": "text", "shelf_id": "integer"}
	name, _, _ := strings.Cut(column, " ")
	columns[name] = strings.TrimPrefix(column, name+" ")
	for _, sql := range []string{"CREATE TABLE makers (id integer PRIMARY KEY, code text UNIQUE)", "INSERT INTO makers VALUES (5, 'ACME'), (6, 'MILL')",
		"CREATE TABLE shelves (id integer PRIMARY KEY, maker_id integer REFERENCES makers ON DELETE CASCADE)", "INSERT INTO shelves VALUES (7, 5), (8, 6)",
		"CREATE TABLE crates (id integer PRIMARY KEY, maker_id " + columns["maker_id"] + ", maker_code " + columns["maker_code"] + ", shelf_id " + columns["shelf_id"] + ")",
		"INSERT INTO crates VALUES (1, 5, 'ACME', 7), (2, 6, 'MILL', 8)"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// An entry does not come back without what it refers to while somebody can still restore that.
func TestAnEntryWaitsForWhatIsInTheTrashBinAsWell(t *testing.T) {
	for _, column := range []string{
		"maker_id integer REFERENCES makers ON DELETE SET NULL", "maker_id integer REFERENCES makers", // which means the primary key
		"maker_code text REFERENCES makers (code) ON DELETE SET NULL",
		"shelf_id integer REFERENCES shelves (id) ON DELETE SET NULL", // the shelf goes with its maker
	} {
		db := newCrates(t, column)
		one, itsMaker := &trash.Entry{Kind: "snippet:crates", Title: "Crate", ObjectID: 1}, &trash.Entry{Kind: "snippet:makers", ObjectID: 5}
		other := &trash.Entry{Kind: "snippet:crates", Title: "Crate", ObjectID: 2}
		var before crate
		if err := errors.Join(db.First(&before, 1).Error, trash.Discard(t.Context(), db, &crate{}, one, true), trash.Discard(t.Context(), db, &maker{}, itsMaker, true),
			trash.Discard(t.Context(), db, &crate{}, other, true)); err != nil {
			t.Fatal(column, err)
		}
		restore := func(e *trash.Entry, model any) error {
			return db.Transaction(func(tx *gorm.DB) error {
				taken, err := trash.Take(tx, e.ID)
				if err != nil {
					return err
				}
				return putBack(tx, taken, model, "entry")
			})
		}
		if err := restore(one, &crate{}); err == nil || err.Error() != "This refers to “(untitled)”, which is in the trash bin as well. Restore that first." {
			t.Errorf("%s: %v", column, err)
		}
		if err := errors.Join(restore(other, &crate{}), restore(itsMaker, &maker{}), restore(one, &crate{})); err != nil {
			t.Fatal(column, err)
		}
		var now crate
		if err := db.First(&now, 1).Error; err != nil || now.String() != before.String() {
			t.Errorf("%s: %s came back as %s, %v", column, before, now, err)
		}
	}
}

// The shelves of a maker go with them and come back, and so does what each shelf refers to, whatever its key looks like.
func TestRowsStillReferToWhatWasThereAllTheTime(t *testing.T) {
	kinds := map[string][2]string{"bytea": {`'\x6ba7b810'`, `'\x6ba7b810'`}, "numeric(10,2)": {"1.50", "1.5"}, "uuid": {"'6ba7b810-9dad-11d1-80b4-00c04fd430c8'", "'6ba7b810-9dad-11d1-80b4-00c04fd430c8'"}}
	if newDB(t).Dialector.Name() == "sqlite" {
		kinds = map[string][2]string{"blob": {"x'6ba7b810'", "x'6ba7b810'"}, "real": {"1e21", "1e21"}, "text COLLATE NOCASE": {"'UA'", "'ua'"}}
	}
	for kind, key := range kinds {
		db := newCrates(t, "maker_id integer")
		for _, sql := range []string{"CREATE TABLE halls (key " + kind + " PRIMARY KEY)", "INSERT INTO halls VALUES (" + key[0] + ")", "ALTER TABLE shelves ADD hall " + kind + " REFERENCES halls (key) ON DELETE SET NULL",
			"UPDATE shelves SET hall = " + key[1]} {
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(sql, err)
			}
		}
		e := &trash.Entry{Kind: "snippet:makers", ObjectID: 5}
		if err := trash.Discard(t.Context(), db, &maker{}, e, true); err != nil {
			t.Fatal(err)
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			taken, err := trash.Take(tx, e.ID)
			if err != nil {
				return err
			}
			return putBack(tx, taken, &maker{}, "entry")
		})
		var shelves int64
		if err := errors.Join(err, db.Table("shelves").Where("hall IS NOT NULL").Count(&shelves).Error); err != nil || shelves != 2 {
			t.Errorf("%s: %d of 2 shelves know their hall, %v", kind, shelves, err)
		}
	}
}

// What an entry refers to can be deleted for good while the entry is in the trash bin.
func TestAnEntryComesBackWithoutWhatIsGoneMeanwhile(t *testing.T) {
	db := newCrates(t, "maker_id integer REFERENCES makers ON DELETE SET NULL")
	rows, err := trash.Read(db.Model(&crate{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.Exec("DELETE FROM crates").Error, db.Exec("DELETE FROM makers WHERE id = 5").Error, putBack(db, &trash.Entry{Data: []trash.Table{rows}}, &crate{}, "crate")); err != nil {
		t.Fatal(err)
	}
	var crates []crate
	if err := db.Order("id").Find(&crates).Error; err != nil || len(crates) != 2 || crates[0].MakerID != nil || crates[1].MakerID == nil || *crates[1].MakerID != 6 {
		t.Errorf("the crates are %+v, %v", crates, err)
	}
}

type team struct {
	ID        uint
	CaptainID *uint
}

// A team refers to its captain, and each player to the team. Its albums go with it as well, and one photo in each of them is the cover.
func TestRowsThatReferToEachOtherComeBack(t *testing.T) {
	for _, onDelete := range []string{"", " ON DELETE SET NULL", " ON DELETE CASCADE"} {
		db := newDB(t)
		testutil.KeepForeignKeys(t, db)
		run := func(statements ...string) {
			t.Helper()
			for _, sql := range statements {
				if err := db.Exec(sql).Error; err != nil {
					t.Fatal(sql, err)
				}
			}
		}
		run("CREATE TABLE teams (id integer PRIMARY KEY)", "CREATE TABLE players (id integer PRIMARY KEY, team_id integer NOT NULL REFERENCES teams ON DELETE CASCADE)",
			"CREATE TABLE albums (id integer PRIMARY KEY, team_id integer REFERENCES teams ON DELETE CASCADE)",
			"CREATE TABLE photos (id integer PRIMARY KEY, file text UNIQUE, album_id integer NOT NULL REFERENCES albums ON DELETE CASCADE)",
			"ALTER TABLE teams ADD captain_id integer REFERENCES players"+onDelete, "ALTER TABLE albums ADD cover_id integer REFERENCES photos"+onDelete,
			"INSERT INTO teams (id) VALUES (1)", "INSERT INTO players VALUES (7, 1), (8, 1)", "UPDATE teams SET captain_id = 7",
			"INSERT INTO albums (id, team_id) VALUES (1, 1), (2, 1), (3, NULL)", "INSERT INTO photos VALUES (4, 'a.jpg', 1), (5, 'b.jpg', 2)", "UPDATE albums SET cover_id = id + 3 WHERE id < 3")
		e := &trash.Entry{Kind: "snippet:teams", ObjectID: 1}
		if err := trash.Discard(t.Context(), db, &team{}, e, true); err != nil {
			t.Fatal(err)
		}
		run("INSERT INTO photos VALUES (6, 'b.jpg', 3)") // so the one of the second album cannot come back
		if err := db.Transaction(func(tx *gorm.DB) error {
			taken, err := trash.Take(tx, e.ID)
			if err != nil {
				return err
			}
			return putBack(tx, taken, &team{}, "entry")
		}); err != nil {
			t.Fatal(err)
		}
		var rows []string
		if err := db.Raw("SELECT 'team ' || id || ': ' || coalesce(captain_id, 0) FROM teams UNION SELECT 'player ' || id || ': ' || team_id FROM players UNION " +
			"SELECT 'album ' || id || ': ' || coalesce(cover_id, 0) FROM albums UNION SELECT 'photo ' || id || ': ' || album_id FROM photos ORDER BY 1").Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Join(rows, ", "), "album 1: 4, album 2: 0, album 3: 0, photo 4: 1, photo 6: 3, player 7: 1, player 8: 1, team 1: 7"; got != want {
			t.Errorf("captain and cover%s: came back as %s, want %s", onDelete, got, want)
		}
	}
}

type dock struct {
	ID   uint
	Name string
}

func (dock) TableName() string { return "shop.docks" }

func TestATableInAnotherSchema(t *testing.T) {
	db := newDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite has none")
	}
	for _, sql := range []string{"CREATE SCHEMA shop", "CREATE TABLE shop.docks (id bigint PRIMARY KEY, name text)", "INSERT INTO shop.docks VALUES (1, 'North')"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows, err := trash.Read(db.Model(&dock{}).Where("id = 1"))
	if err != nil || rows.Name != "shop.docks" || len(rows.Rows) != 1 {
		t.Fatalf("the trash has %+v, %v", rows, err)
	}
	if err := errors.Join(db.Delete(&dock{}, 1).Error, putBack(db, &trash.Entry{Data: []trash.Table{rows}}, &dock{}, "dock")); err != nil {
		t.Fatal(err)
	}
	var back dock
	if err := db.Take(&back).Error; err != nil || back.Name != "North" {
		t.Errorf("it came back as %+v, %v", back, err)
	}
}
