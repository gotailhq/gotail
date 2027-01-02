package cleancommit

import (
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// GORM begins a transaction for every save, then saves what the row refers to, such as the author of a story, and asks the clauses of GoTail
// only after that. Some of their work has to come before all of it: what takes long, such as receiving a file, and the signal BeforeSave. That
// may save something itself, and on SQLite only one can write at a time. With a limit for the connections it would also wait for one while
// GORM holds another, and a few saves at once would wait for each other for ever.

// Early is a clause with such work.
type Early interface {
	clause.Interface
	// Early returns what ModifyStatement needs later, or nil when the clause has nothing to do with the statement. undo leaves no traces when
	// the statement fails.
	Early(stmt *gorm.Statement) (found any, undo func(), err error)
}

type early struct {
	found any
	undo  func()
}

const isEarly = "gotail:early"

// Found is for ModifyStatement: what Early has returned. In a program without gotail.New it runs only now, when GORM has begun already.
func Found(stmt *gorm.Statement, c Early) (found any, undo func(), err error) {
	if e := earlyOf(stmt.DB); e != nil {
		stmt.DB.InstanceSet(isEarly, (*early)(nil))
		return e.found, e.undo, nil
	}
	if stmt.DB.Plugins[guard{}.Name()] == nil {
		back, err := stepAside(stmt)
		if err != nil {
			return nil, nil, err
		}
		defer back()
	}
	return c.Early(stmt)
}

// stepAside lets Early read beside the transaction that GORM has begun for the statement, as if that had not begun yet. In one of the
// project, which has things that nobody else sees, and without another free connection it has to read inside, after WriteFirst.
func stepAside(stmt *gorm.Statement) (back func(), err error) {
	tx := stmt.ConnPool
	if _, inTx := tx.(gorm.TxCommitter); !inTx {
		return func() {}, nil
	}
	if _, isGORMs := stmt.DB.InstanceGet("gorm:started_transaction"); isGORMs {
		stmt.ConnPool = stmt.DB.Config.ConnPool
		if open, err := stmt.DB.DB(); err == nil {
			if now := open.Stats(); now.MaxOpenConnections == 0 || now.InUse < now.MaxOpenConnections {
				return func() { stmt.ConnPool = tx }, nil
			}
		}
		stmt.ConnPool = tx
	}
	return func() {}, WriteFirst(stmt.DB.Session(&gorm.Session{NewDB: true, Context: stmt.Context}), stmt.Schema)
}

// WriteFirst begins a transaction with a write to the table of s that changes nothing: SQLite refuses one that reads first, when another has
// saved since.
func WriteFirst(tx *gorm.DB, s *schema.Schema) error {
	if tx.Dialector.Name() != "sqlite" {
		return nil
	}
	key := clause.Column{Name: s.PrioritizedPrimaryField.DBName}
	return tx.Exec("UPDATE ? SET ? = ? WHERE 1 = 0", clause.Table{Name: s.Table}, key, key).Error
}

func earlyOf(db *gorm.DB) *early {
	v, _ := db.InstanceGet(isEarly)
	e, _ := v.(*early)
	return e
}

func beforeAll(isNew bool) func(db *gorm.DB) {
	return func(db *gorm.DB) {
		stmt := db.Statement
		if db.Error != nil || db.DryRun || stmt.Schema == nil || stmt.SQL.Len() > 0 || isNew && stmt.Unscoped { // GORM does not ask them then
			return
		}
		clauses := stmt.Schema.CreateClauses
		if !isNew {
			clauses = stmt.Schema.UpdateClauses
		}
		for _, c := range clauses {
			c, ok := c.(Early)
			if !ok {
				continue
			}
			if !isNew {
				callbacks.SetupUpdateReflectValue(db) // GORM does it once more, after it has begun
			}
			found, undo, err := c.Early(stmt)
			if db.AddError(err) == nil && found != nil {
				db.InstanceSet(isEarly, &early{found, undo})
			}
			return
		}
	}
}

// afterAll is for a statement that has failed before its clause had its turn.
func afterAll(db *gorm.DB) {
	if e := earlyOf(db); e != nil {
		db.InstanceSet(isEarly, (*early)(nil)) // the project may go on with the same statement
		e.undo()
	}
}
