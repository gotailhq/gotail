package instead_test

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"gotail.org/internal/instead"
	"gotail.org/internal/testutil"
)

// loud takes part in the statements about a boat, and writes its name in capitals.
type loud struct{}

func (loud) CreateClauses(*schema.Field) []clause.Interface { return []clause.Interface{creates{}} }
func (loud) UpdateClauses(*schema.Field) []clause.Interface { return []clause.Interface{renames{}} }
func (loud) DeleteClauses(*schema.Field) []clause.Interface { return []clause.Interface{sinks{}} }

type (
	creates struct{ instead.Clause }
	renames struct{ instead.Clause }
	sinks   struct{ instead.Clause }
)

type boat struct {
	ID     uint
	Name   string `gorm:"unique"`
	Hook   loud   `gorm:"-"`
	Refuse bool   `gorm:"-"` // once everything is stored
}

func (b *boat) AfterSave(*gorm.DB) error {
	if b.Refuse {
		return errors.New("refused")
	}
	return nil
}

var heard []string

func hear(end *instead.End, name string) {
	place := "alone"
	if end.In != nil {
		place = "in a transaction"
	}
	end.Stored(func() { heard = append(heard, name+" is stored "+place) })
	end.Undone(func() { heard = append(heard, name+" is undone") })
}

func (creates) ModifyStatement(stmt *gorm.Statement) {
	instead.Do(stmt, func(db *gorm.DB, end *instead.End) (n int64, err error) {
		var ids []uint
		_, isFree := stmt.Clauses["ON CONFLICT"]
		for row := range instead.RowsOf(stmt) {
			b := row.Addr().Interface().(*boat)
			b.Name = strings.ToUpper(b.Name)
			hear(end, b.Name)
			if isFree && b.Name == "ANNA" { // there is one
				ids = append(ids, 0)
				continue
			}
			if err := db.Raw("INSERT INTO boats (name) VALUES (?) RETURNING id", b.Name).Scan(&b.ID).Error; err != nil {
				return 0, err
			}
			ids = append(ids, b.ID)
		}
		instead.ReturnIDs(stmt, ids)
		return int64(len(ids)), nil
	})
}

func (renames) ModifyStatement(stmt *gorm.Statement) {
	each(stmt, "UPDATE boats SET name = name || '!' WHERE id IN ?")
}
func (sinks) ModifyStatement(stmt *gorm.Statement) { each(stmt, "DELETE FROM boats WHERE id IN ?") }

func each(stmt *gorm.Statement, does string) {
	about, err := instead.About(stmt)
	if stmt.DB.AddError(err) != nil {
		return
	}
	instead.Do(stmt, func(db *gorm.DB, _ *instead.End) (int64, error) {
		var ids []uint
		if err := about(db).Pluck("id", &ids).Error; err != nil {
			return 0, err
		}
		return int64(len(ids)), db.Exec(does, ids).Error
	})
}

func harbour(t *testing.T) (db *gorm.DB, names func() string) {
	t.Helper()
	db = testutil.NewTestDB(t, &boat{})
	heard = nil
	return db, func() string {
		var all []string
		if err := db.Raw("SELECT name FROM boats ORDER BY id").Scan(&all).Error; err != nil {
			t.Error(err)
		}
		return strings.Join(all, " ")
	}
}

func expect(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(heard, want) {
		t.Errorf("heard %q, want %q", heard, want)
	}
	heard = nil
}

// GORM would fill the list with what its own statement answers.
func TestReturningIsRefusedWhereItGivesNothingBack(t *testing.T) {
	db, names := harbour(t)
	emma := boat{Name: "Emma"}
	if err := db.Clauses(clause.Returning{}).Create(&emma).Error; err != nil || emma.ID == 0 || emma.Name != "EMMA" {
		t.Errorf("a Create gives %+v, %v", emma, err)
	}
	var gone []boat
	for _, err := range []error{
		db.Clauses(clause.Returning{}).Where("name = ?", "EMMA").Delete(&gone).Error,
		db.Model(&gone).Clauses(clause.Returning{}).Where("name = ?", "EMMA").Update("name", "x").Error,
	} {
		if err == nil || !strings.Contains(err.Error(), "read them with Find before") {
			t.Errorf("a change with clause.Returning gives %v", err)
		}
	}
	if got := names(); got != "EMMA" {
		t.Errorf("there are %s", got)
	}
}

func TestGORMThinksThatItHasDoneIt(t *testing.T) {
	db, names := harbour(t)
	anna := boat{Name: "Anna"}
	if made := db.Create(&anna); made.Error != nil || made.RowsAffected != 1 || anna.ID == 0 {
		t.Errorf("made %+v: %d rows, %v", anna, made.RowsAffected, made.Error)
	}
	more := []*boat{{Name: "Berta"}, {Name: "Carla"}}
	if made := db.Create(&more); made.Error != nil || made.RowsAffected != 2 || more[0].ID == 0 || more[1].ID == more[0].ID {
		t.Errorf("made %+v and %+v: %d rows, %v", more[0], more[1], made.RowsAffected, made.Error)
	}
	expect(t, "ANNA is stored alone", "BERTA is stored alone", "CARLA is stored alone")

	some := []boat{{Name: "Dora"}, {Name: "Anna"}, {Name: "Emma"}}
	if made := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&some); made.Error != nil || some[0].ID == 0 || some[1].ID != 0 || some[2].ID != some[0].ID+1 {
		t.Errorf("made %+v, %v", some, made.Error)
	}
	db.Delete(&some[0])
	db.Delete(&some[2])
	if done := db.Model(&anna).Update("name", "x"); done.Error != nil || done.RowsAffected != 1 {
		t.Errorf("one: %d rows, %v", done.RowsAffected, done.Error)
	}
	if done := db.Model(&boat{}).Where("name LIKE ?", "%A").Update("name", "x"); done.Error != nil || done.RowsAffected != 2 {
		t.Errorf("by a condition: %d rows, %v", done.RowsAffected, done.Error)
	}
	if got := names(); got != "ANNA! BERTA! CARLA!" {
		t.Errorf("there are %s", got)
	}
	if done := db.Delete(&more); done.Error != nil || done.RowsAffected != 2 || names() != "ANNA!" {
		t.Errorf("deleted %d, %v, and there are %s", done.RowsAffected, done.Error, names())
	}
	for what, done := range map[string]*gorm.DB{"update": db.Model(&boat{}).Update("name", "x"), "delete": db.Delete(&boat{})} {
		if !errors.Is(done.Error, gorm.ErrMissingWhereClause) {
			t.Errorf("%s all: %v", what, done.Error)
		}
	}
	if done := db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&boat{}); done.Error != nil || names() != "" {
		t.Errorf("if that is allowed: %v, and there are %s", done.Error, names())
	}
}

// db.Model(&anna) says which boat it is, also when the condition is true for others, and when Delete has another one.
func TestADeleteIsAboutItsModel(t *testing.T) {
	db, names := harbour(t)
	boats := []*boat{{Name: "Anna"}, {Name: "Berta"}, {Name: "Carla"}, {Name: "Dora"}, {Name: "Emma"}}
	db.Create(&boats)
	for _, c := range []struct {
		do   func() *gorm.DB
		rows int64
		left string
	}{
		{func() *gorm.DB { return db.Model(boats[0]).Where("name LIKE ?", "%A").Delete(&boat{}) }, 1, "BERTA CARLA DORA EMMA"},
		{func() *gorm.DB { return db.Model(&boats).Where("name LIKE ?", "C%").Delete(&boat{}) }, 1, "BERTA DORA EMMA"},
		{func() *gorm.DB { return db.Model(boats[1]).Delete(boats[3]) }, 0, "BERTA DORA EMMA"},
		{func() *gorm.DB { return db.Model(boats[1]).Delete(&boat{}) }, 1, "DORA EMMA"},
		{func() *gorm.DB { return db.Delete(&[1]*boat{boats[3]}) }, 1, "EMMA"},
	} {
		if done := c.do(); done.Error != nil || done.RowsAffected != c.rows || names() != c.left {
			t.Errorf("%d rows, %v, and there are %s, want %s", done.RowsAffected, done.Error, names(), c.left)
		}
	}
}

func TestTheEndIsAfterTheCommit(t *testing.T) {
	db, names := harbour(t)
	if err := db.Create(&boat{Name: "Anna", Refuse: true}).Error; err == nil || names() != "" {
		t.Errorf("%v, and there are %s", err, names())
	}
	expect(t, "ANNA is undone") // GORM has rolled it back
	db.Create(&boat{Name: "Anna"})
	expect(t, "ANNA is stored alone")
	if err := db.Create(&[]boat{{Name: "Berta"}, {Name: "Anna"}}).Error; err == nil || names() != "ANNA" {
		t.Errorf("twice: %v, and there are %s", err, names())
	}
	expect(t, "BERTA is undone", "ANNA is undone")

	err := db.Transaction(func(tx *gorm.DB) error {
		tx.Create(&boat{Name: "Carla"})
		expect(t, "CARLA is stored in a transaction")
		// What fails in there has to leave the rest as it is.
		if err := tx.Transaction(func(tx *gorm.DB) error { return tx.Create(&boat{Name: "Anna"}).Error }); err == nil {
			t.Error("there are two of the same name")
		}
		expect(t, "ANNA is undone")
		return tx.Create(&boat{Name: "Dora"}).Error
	})
	if err != nil || names() != "ANNA CARLA DORA" {
		t.Errorf("%v, and there are %s", err, names())
	}
	heard = nil
	if err := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Create(&boat{Name: "Emma"}).Error; err != nil {
		t.Error(err)
	}
	expect(t, "EMMA is stored alone")
}

// Without a transaction of GORM, the second statement would begin half of one, and nobody could save anything in SQLite any more.
func TestCodeGoesOnWithTheSameHandle(t *testing.T) {
	db, names := harbour(t)
	for _, own := range []*gorm.DB{db, db.Session(&gorm.Session{SkipDefaultTransaction: true})} {
		creates := own.Omit("nothing")
		anna, berta := boat{Name: "Anna"}, boat{Name: "Berta"}
		if err := errors.Join(creates.Create(&anna).Error, creates.Create(&berta).Error); err != nil {
			t.Fatal(err)
		}
		expect(t, "ANNA is stored alone", "BERTA is stored alone")
		renames := own.Model(&anna)
		for range 2 {
			if done := renames.Update("name", "x"); done.Error != nil || done.RowsAffected != 1 {
				t.Errorf("%d rows, %v", done.RowsAffected, done.Error)
			}
		}
		somebody := func(tx *gorm.DB) error { return tx.Exec("DELETE FROM boats WHERE name = 'BERTA'").Error }
		if err := db.Transaction(somebody); err != nil || names() != "ANNA!!" {
			t.Errorf("somebody else deletes one: %v, and there are %s", err, names())
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			again := tx.Model(&anna)
			return errors.Join(again.Update("name", "x").Error, again.Delete(&boat{}).Error, errors.New("changed my mind"))
		}); err == nil || names() != "ANNA!!" {
			t.Errorf("%v, and there are %s", err, names())
		}
		db.Delete(&anna)
	}
}

// GORM warns of slow SQL, and what is done in place of a statement may read a photo or run a signal.
func TestTheLogHasOnlyWhatTheDatabaseWasAsked(t *testing.T) {
	db, _ := harbour(t)
	var said strings.Builder
	db.Logger = logger.New(log.New(&said, "", 0), logger.Config{LogLevel: logger.Info, SlowThreshold: time.Nanosecond})
	anna := boat{Name: "Anna"}
	if err := errors.Join(db.Create(&anna).Error, db.Model(&anna).Update("name", "x").Error, db.Delete(&anna).Error); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"INSERT INTO boats", "UPDATE boats", "DELETE FROM boats"} {
		if !strings.Contains(said.String(), want) {
			t.Errorf("%s is not in the log", want)
		}
	}
	if strings.Contains(said.String(), "GoTail") || strings.Contains(said.String(), "AS ids") {
		t.Errorf("the log has more:\n%s", &said)
	}
	said.Reset()
	if err := db.Create(&boat{Name: "Berta", Refuse: true}).Error; err == nil {
		t.Error("nobody has refused it")
	}
	if err := errors.Join(db.Create(&boat{Name: "Carla"}).Error, db.Create(&boat{Name: "Carla"}).Error); err == nil || !strings.Contains(said.String(), err.Error()) {
		t.Errorf("%v is not in the log:\n%s", err, &said)
	}
}

func TestAHandleKnowsNothingOfTheStatement(t *testing.T) {
	db, _ := harbour(t)
	var found int64
	about := ""
	if err := db.Callback().Query().Before("gorm:query").Register("ask", func(q *gorm.DB) {
		if q.Statement.Table == "boats" && about == "" {
			about = "asking"
			fresh := instead.Handle(q.Statement)
			about = fmt.Sprint(fresh.Table("boats").Count(&found).Error, fresh.Statement.Table)
		}
	}); err != nil {
		t.Fatal(err)
	}
	db.Create(&boat{Name: "Anna"})
	var all []boat
	if err := db.Where("name = ?", "nobody").Find(&all).Error; err != nil || found != 1 || about != "<nil>" {
		t.Errorf("%v, %d boats, %s", err, found, about)
	}
}
