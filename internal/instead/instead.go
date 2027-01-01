// Package instead lets GoTail do itself what a statement of GORM is about. GORM asks the type of every field whether it takes part in a
// statement, as gorm.DeletedAt does. Such a type can take part for the whole row: it does what GORM would do, with everything that belongs
// to it, and leaves GORM only a statement without any effect. So all ways to change something with GORM work, with any handle.
package instead

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Clause is the part of a clause that has no SQL. What it is for is in the ModifyStatement of the type that embeds it.
type Clause struct{}

func (Clause) Name() string               { return "" }
func (Clause) Build(clause.Builder)       {}
func (Clause) MergeClause(*clause.Clause) {}

const isDone = "/* done by GoTail */"

var errReturning = errors.New("gotail: clause.Returning gives nothing back for pages, images and documents: read them with Find before you change them")

// Do runs do in place of stmt, with a handle on the same connection. GORM gets the number of rows from it, and thinks that it has changed
// them itself.
func Do(stmt *gorm.Statement, do func(db *gorm.DB, end *End) (rows int64, err error)) {
	db, end := stmt.DB, &End{}
	stmt.SQL.WriteString(isDone)
	own := Handle(stmt)
	isGORMs := IsGORMs(stmt)
	if _, inTx := stmt.ConnPool.(gorm.TxCommitter); inTx && !isGORMs {
		end.In = own
	}
	var rows int64
	var err error
	if _, asks := stmt.Clauses["RETURNING"]; asks && !slices.Contains(stmt.BuildClauses, "INSERT") { // a Create fills its rows anyway
		err = errReturning
	} else {
		rows, err = do(own, end)
	}
	if db.AddError(err) != nil {
		run(end.undone)
		return
	}
	done := &answered{ConnPool: stmt.ConnPool, stmt: stmt, rows: rows}
	if isGORMs {
		done.end = end
	} else {
		run(end.stored) // in a transaction of the project, or without any
	}
	stmt.ConnPool = done
}

// Handle is a new handle on the connection of stmt, with its context.
func Handle(stmt *gorm.Statement) *gorm.DB {
	fresh := stmt.DB.Session(&gorm.Session{NewDB: true}).Set("gotail:instead", true) // Set forgets the table of stmt
	fresh = fresh.Session(&gorm.Session{Context: stmt.Context})
	fresh.DisableNestedTransaction = false // what fails in the middle has to leave no traces
	return fresh
}

// IsGORMs reports whether GORM has begun a transaction for the statement alone.
func IsGORMs(stmt *gorm.Statement) bool {
	_, is := stmt.DB.InstanceGet("gorm:started_transaction")
	return is
}

// End is when the change of a statement is stored, or is not.
type End struct {
	In *gorm.DB // the transaction of the project that the statement is a part of, or nil. Nobody knows when that ends.

	IsAsked bool // the project has seen the rows already, see Rows.Before

	stored, undone []func()
}

// Stored runs fn when the change is stored. In a transaction of the project that is when the statement is over.
func (e *End) Stored(fn func()) { e.stored = append(e.stored, fn) }

// Undone runs fn when the change has failed, or its COMMIT.
func (e *End) Undone(fn func()) { e.undone = append(e.undone, fn) }

func run(all []func()) {
	for _, fn := range all {
		fn()
	}
}

// answered is the connection for a statement that is done already.
type answered struct {
	gorm.ConnPool
	stmt *gorm.Statement
	rows int64
	end  *End // of the transaction that GORM has begun for the statement, or nil
}

// giveBack lets the project go on with the same handle: this connection has a Commit, and would look like a transaction to the next statement.
// GORM does it itself after a transaction of its own.
//
// It also lets GORM log nothing about its own statement, which seems to take as long as everything that was done in its place: with a photo
// in it, that would be slow SQL. What GoTail has asked the database meanwhile is in the log anyway.
func (a *answered) giveBack(query string) {
	if a.end == nil {
		a.stmt.ConnPool = a.ConnPool
	}
	if query == a.stmt.SQL.String() {
		a.stmt.SQL.Reset()
	}
}

func (a *answered) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	a.giveBack(query)
	if query == isDone {
		return driver.RowsAffected(a.rows), nil
	}
	return a.ConnPool.ExecContext(ctx, query, args...)
}

func (a *answered) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	a.giveBack(query)
	if query == isDone { // the IDs are in the rows already
		query, args = "SELECT 1 AS id WHERE 1 = 0", nil
	}
	return a.ConnPool.QueryContext(ctx, query, args...)
}

func (a *answered) Commit() error {
	err := a.ConnPool.(gorm.TxCommitter).Commit()
	if a.end != nil {
		if err == nil {
			run(a.end.stored)
		} else {
			run(a.end.undone)
		}
	}
	return err
}

func (a *answered) Rollback() error {
	err := a.ConnPool.(gorm.TxCommitter).Rollback()
	if a.end != nil {
		run(a.end.undone)
	}
	return err
}

// ReturnIDs lets the statement of a Create give back the IDs of its rows, because GORM reads them and the number of rows from there. The ID
// of a row that was not stored is 0.
func ReturnIDs(stmt *gorm.Statement, ids []uint) {
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	isList := stmt.ReflectValue.Kind() != reflect.Struct
	var values []string
	for _, id := range ids {
		if conflict.DoNothing && isList { // GORM passes over all of the list that have an ID, and puts what comes back into the others
			id = 0
		} else if id == 0 {
			continue
		}
		values = append(values, fmt.Sprintf("(%d)", id))
	}
	if len(values) > 0 {
		stmt.SQL.Reset()
		stmt.SQL.WriteString("SELECT column1 AS id FROM (VALUES " + strings.Join(values, ",") + ") AS ids")
	}
}

// IsNothing reports whether v is NULL for the database, such as an empty gorm.DeletedAt.
func IsNothing(v any) bool {
	if given := reflect.ValueOf(v); !given.IsValid() || given.Kind() == reflect.Pointer && given.IsNil() {
		return true
	}
	given, ok := v.(driver.Valuer)
	if !ok {
		return false
	}
	stored, err := given.Value()
	return err == nil && stored == nil
}

// RowsOf are the structs that a statement has: that of Create(&photo), or each one of a list.
func RowsOf(stmt *gorm.Statement) iter.Seq[reflect.Value] { return rowsIn(stmt.ReflectValue) }

func rowsIn(rows reflect.Value) iter.Seq[reflect.Value] {
	return func(yield func(reflect.Value) bool) {
		if k := rows.Kind(); k != reflect.Slice && k != reflect.Array {
			yield(rows)
			return
		}
		for i := range rows.Len() {
			if !yield(reflect.Indirect(rows.Index(i))) {
				return
			}
		}
	}
}

// NotDeleted is where GORM notes in a statement that it has added a condition to leave out what is deleted.
const NotDeleted = "soft_delete_enabled"

// About finds the rows that an Update or a Delete changes: those of its conditions, and those of db.Model(&photo) or db.Delete(&photos). It
// refuses a statement without either, as GORM does.
func About(stmt *gorm.Statement) (rows func(db *gorm.DB) *gorm.DB, err error) {
	where, hasWhere := stmt.Clauses["WHERE"]
	if _, hasRead := stmt.Clauses[NotDeleted]; hasRead { // the project has read something with the same handle before
		of, _ := where.Expression.(clause.Where)
		hasWhere = len(of.Exprs) > 1
		delete(stmt.Clauses, NotDeleted) // or GORM asks for two conditions
	}
	own, model := idsIn(stmt, stmt.ReflectValue), []any(nil)
	if stmt.ReflectValue.CanAddr() && stmt.Dest != stmt.Model { // db.Model(&photo).Delete(&media.Image{}) is about photo
		if model = idsIn(stmt, reflect.Indirect(reflect.ValueOf(stmt.Model))); slices.Equal(own, model) { // as in an Update
			model = nil
		}
	}
	if !hasWhere && len(own)+len(model) == 0 && !stmt.DB.AllowGlobalUpdate {
		return nil, gorm.ErrMissingWhereClause
	}
	if !hasWhere { // GORM only looks whether there is one
		stmt.AddClause(clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "1 = 1"}}})
	}
	return func(db *gorm.DB) *gorm.DB {
		q := db.Model(reflect.New(stmt.Schema.ModelType).Interface())
		if hasWhere {
			q.Statement.Clauses["WHERE"] = where
		}
		for _, name := range []string{"LIMIT", "ORDER BY"} {
			if c, ok := stmt.Clauses[name]; ok {
				q.Statement.Clauses[name] = c
			}
		}
		for _, ids := range [][]any{own, model} {
			if len(ids) > 0 {
				q = q.Where(clause.IN{Column: stmt.Schema.PrioritizedPrimaryField.DBName, Values: ids})
			}
		}
		return q
	}, nil
}

func idsIn(stmt *gorm.Statement, v reflect.Value) (ids []any) {
	if k := v.Kind(); k != reflect.Struct && k != reflect.Slice && k != reflect.Array {
		return nil
	}
	for row := range rowsIn(v) {
		if id, isZero := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, row); !isZero {
			ids = append(ids, id)
		}
	}
	return ids
}
