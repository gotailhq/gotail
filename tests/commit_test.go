package tests

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
)

// wire notes what goes to the database: the first word of everything that changes something there, and where a transaction begins and ends.
type wire struct {
	gorm.ConnPool
	sent *[]string
}

func (w wire) note(query string) {
	if word := strings.ToUpper(strings.Fields(query)[0]); word != "SELECT" {
		*w.sent = append(*w.sent, word)
	}
}

func (w wire) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	w.note(query)
	return w.ConnPool.ExecContext(ctx, query, args...)
}

func (w wire) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	w.note(query)
	return w.ConnPool.QueryContext(ctx, query, args...)
}

type wireOutside struct{ wire }

func (w wireOutside) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	w.note("BEGIN")
	tx, err := w.ConnPool.(gorm.ConnPoolBeginner).BeginTx(ctx, opts)
	return &wireInside{wire{tx, w.sent}}, err
}

type wireInside struct{ wire }

func (w *wireInside) Commit() error {
	w.note("COMMIT")
	return w.ConnPool.(gorm.TxCommitter).Commit()
}

func (w *wireInside) Rollback() error {
	w.note("ROLLBACK")
	return w.ConnPool.(gorm.TxCommitter).Rollback()
}

// wired is a handle that notes what its statements send.
func wired(t *testing.T, db *gorm.DB) (own *gorm.DB, sent *[]string) {
	own, sent = db.Session(&gorm.Session{Context: t.Context()}), new([]string)
	own.Config.ConnPool = wireOutside{wire{db.ConnPool, sent}}
	own.Statement.ConnPool = own.Config.ConnPool
	return own, sent
}

// What GoTail writes for a statement belongs to the transaction of that. A step that GORM runs after its COMMIT may fail when half of it is
// stored, and somebody else may see that half. A step says with Before("gorm:commit_or_rollback_transaction") that it comes earlier.
func TestNothingIsWrittenAfterTheCommit(t *testing.T) {
	db, sent := wired(t, shop(t, gotail.Config{}).DB())
	hooks.BeforeSave(func(_ context.Context, w *ware) error { w.Stock++; return nil })
	rope := ware{Name: "Rope"}
	for _, step := range []struct {
		name string
		do   func() error
		want string
	}{
		{"Create", func() error { return db.Create(&rope).Error }, "BEGIN INSERT COMMIT"},
		{"Save", func() error { return db.Save(&rope).Error }, "BEGIN UPDATE COMMIT"},
		{"Update", func() error { return db.Model(&rope).Update("name", "Cord").Error }, "BEGIN UPDATE UPDATE COMMIT"}, // and what the signal has changed
		{"Delete", func() error { return db.Unscoped().Delete(&rope).Error }, "BEGIN DELETE COMMIT"},
	} {
		*sent = nil
		if ok(t, step.do()); strings.Join(*sent, " ") != step.want {
			t.Errorf("%s sends %s, want %s", step.name, strings.Join(*sent, " "), step.want)
		}
	}
}
