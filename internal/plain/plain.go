// Package plain knows the database of a program that has no gotail.New, such as an API with the same models. A field with the ID of an
// image or of an author gets it from here when it is asked for more.
package plain

import (
	"context"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var last atomic.Pointer[gorm.DB]

// DB is the handle that such a program has used last, or nil.
func DB() *gorm.DB { return last.Load() }

// Use notes db, but not a transaction of it, which ends.
func Use(db *gorm.DB) {
	if own := last.Load(); own != nil && own.Statement.ConnPool == db.Config.ConnPool {
		return
	}
	fresh := db.Session(&gorm.Session{NewDB: true}).Set("gotail:plain", true) // Set forgets the table of the statement
	own := fresh.Session(&gorm.Session{Context: context.Background()})
	own.Statement.ConnPool = db.Config.ConnPool
	last.Store(own)
}

// Forget is for tests.
func Forget() { last.Store(nil) }

// Clauses is for the QueryClauses of such a field. GORM asks for them when it reads a struct with it.
func Clauses() []clause.Interface { return []clause.Interface{Note{}} }

// Note is a clause without any SQL.
type Note struct{}

func (Note) Name() string                         { return "" }
func (Note) Build(clause.Builder)                 {}
func (Note) MergeClause(*clause.Clause)           {}
func (Note) ModifyStatement(stmt *gorm.Statement) { Use(stmt.DB) }
