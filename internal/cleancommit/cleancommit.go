// Package cleancommit gives the lock of SQLite back when a COMMIT has failed, lets every transaction wait for the lock at its start,
// and ends the transaction of a save that panics.
//
// SQLite refuses at once to write in a transaction that has read something before, when somebody else has saved since. So one that may
// write takes the lock when it begins. The small one that GORM puts around every save does not: it writes first, and a hook of the
// project, which runs inside of it, may save something with another handle.
//
// A COMMIT waits until nobody reads, and gives up after a while. SQLite keeps the transaction then, for another try, and with it a lock
// that nobody else gets past. database/sql takes the transaction for over and hands the connection to the next one, so the site would stand
// still until it is started again.
//
// GORM puts a transaction around every save, and leaves it open when a method of the model panics inside of it. The panic is an answer
// like any other for GoTail, but that lock of SQLite, or that connection to PostgreSQL, would never come back.
//
// And it notices when a transaction of the project is over, because the signals of what was saved in it have to wait for that.
package cleancommit

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/hooks"
	"gotail.org/internal/refusal"
)

// Use changes db itself, because the transactions of the project need this as well.
func Use(db *gorm.DB) {
	UseGuard(db)
	isSQLite := db.Dialector.Name() == "sqlite"
	switch open := db.ConnPool.(type) {
	case *sql.DB:
		db.ConnPool = pool{open, isSQLite}
		db.Statement.ConnPool = db.ConnPool
	case *gorm.PreparedStmtDB:
		inside, ok := open.ConnPool.(*sql.DB)
		if !ok {
			return
		}
		open.ConnPool = pool{inside, isSQLite}
	default:
		return
	}
	if !isSQLite {
		return
	}
	const begin = "gorm:begin_transaction"
	on, log := db.Callback(), db.Config.Logger
	db.Config.Logger = logger.Discard // GORM has a line for each
	defer func() { db.Config.Logger = log }()
	for _, of := range []struct {
		get     func(name string) func(*gorm.DB)
		replace func(name string, step func(*gorm.DB)) error
	}{{on.Create().Get, on.Create().Replace}, {on.Update().Get, on.Update().Replace}, {on.Delete().Get, on.Delete().Replace}} {
		step := of.get(begin)
		if step == nil {
			continue
		}
		_ = of.replace(begin, func(save *gorm.DB) {
			// Only this one transaction is GORM's. One that a signal begins with the same context is the project's.
			ctx := save.Statement.Context
			defer func() { save.Statement.Context = ctx }()
			save.Statement.Context = context.WithValue(ctx, singleSave{}, true)
			step(save)
		})
	}
}

// WithoutPrepared is a handle for what comes after a save. With PrepareStmt, GORM prepares a statement once, and everybody else who has the
// same one waits for that. When it needs a connection for it, and those who wait have them all, nobody goes on any more.
func WithoutPrepared(db *gorm.DB) *gorm.DB {
	prepared, ok := db.ConnPool.(*gorm.PreparedStmtDB)
	if !ok {
		return db
	}
	own := db.Session(&gorm.Session{NewDB: true, Context: context.Background()})
	own.Statement.ConnPool, own.Config.ConnPool, own.Config.PrepareStmt = prepared.ConnPool, prepared.ConnPool, false
	return own
}

// singleSave is in the context of a transaction that GORM has begun by itself.
type singleSave struct{}

type pool struct {
	*sql.DB
	isSQLite bool
}

func (p pool) GetDBConn() (*sql.DB, error) { return p.DB, nil }

func (p pool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if !p.isSQLite {
		tx, err := p.DB.BeginTx(ctx, opts)
		if err != nil {
			return nil, err
		}
		return &transaction{Tx: tx, db: p.DB}, nil
	}
	conn, err := p.Conn(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, opts)
	if err == nil && ctx.Value(singleSave{}) == nil && (opts == nil || !opts.ReadOnly) {
		if _, err = tx.ExecContext(ctx, "COMMIT; BEGIN IMMEDIATE"); err != nil { // database/sql can only say BEGIN
			_ = tx.Rollback()
		}
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &transaction{Tx: tx, db: p.DB, conn: conn}, nil
}

// ErrorOf returns the error of a save or a deletion that is over. When a method of the model has refused it, such as BeforeSave, that is a
// hooks.Refusal: an editor gets to read what it says.
func ErrorOf(done *gorm.DB) error {
	if _, byMethod := done.InstanceGet(refused); byMethod && done.Error != nil {
		return &hooks.Refusal{Err: done.Error}
	}
	return done.Error
}

const (
	refused = "gotail:refused"
	counted = "gotail:counted"
)

// Count says how many rows a Create has stored. GORM counts what it gets back, and in a list with OnConflict{DoNothing: true} also those
// that were there already.
func Count(save *gorm.DB, rows int64) { save.InstanceSet(counted, rows) }

// IsCounted reports whether GoTail has done what a statement is about with others of its own.
func IsCounted(db *gorm.DB) bool {
	_, is := db.InstanceGet(counted)
	return is
}

// UseGuard is the part of Use about the steps of a save. It also lets the clauses of GoTail do something before all of them, see Early.
func UseGuard(db *gorm.DB) { _ = db.Use(guard{}) } // the only error is that it was there already

type guard struct{}

func (guard) Name() string { return "gotail:guard" }

// Initialize replaces the steps of a save that call methods of the model.
func (guard) Initialize(db *gorm.DB) error {
	log := db.Config.Logger
	db.Config.Logger = logger.Discard // GORM has a line for each
	defer func() { db.Config.Logger = log }()
	on := db.Callback()
	for _, of := range []struct {
		get     func(name string) func(*gorm.DB)
		replace func(name string, step func(*gorm.DB)) error
		steps   []string
	}{
		{on.Create().Get, on.Create().Replace, []string{"before_create", "save_before_associations", "create", "save_after_associations", "after_create"}},
		{on.Update().Get, on.Update().Replace, []string{"before_update", "save_before_associations", "update", "save_after_associations", "after_update"}},
		{on.Delete().Get, on.Delete().Replace, []string{"before_delete", "delete_before_associations", "delete", "after_delete"}},
	} {
		for _, name := range of.steps {
			step := of.get("gorm:" + name)
			if step == nil {
				continue
			}
			isMethod := strings.HasPrefix(name, "before_") || strings.HasPrefix(name, "after_")
			if err := of.replace("gorm:"+name, func(save *gorm.DB) {
				isOver, before := false, save.Error
				defer func() {
					if isOver {
						return
					}
					if _, isOwn := save.InstanceGet("gorm:started_transaction"); isOwn {
						save.Rollback()
					}
				}()
				step(save)
				isOver = true
				var no *refusal.Error
				if errors.As(save.Error, &no) {
					save.Statement.SQL.Reset() // or GORM logs it like an error of the database, when an editor has only typed something wrong
				}
				if rows, ok := save.InstanceGet(counted); ok && name == "create" && save.Error == nil {
					if save.RowsAffected = rows.(int64); save.Statement.Result != nil {
						save.Statement.Result.RowsAffected = save.RowsAffected
					}
				}
				if isMethod && before == nil && save.Error != nil {
					save.InstanceSet(refused, true)
				}
			}); err != nil {
				return err
			}
		}
	}
	return errors.Join(
		on.Create().Before("*").Register("gotail:early", beforeAll(true)), on.Create().After("*").Register("gotail:late", afterAll),
		on.Update().Before("*").Register("gotail:early", beforeAll(false)), on.Update().After("*").Register("gotail:late", afterAll),
	)
}
