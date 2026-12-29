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
package cleancommit

import (
	"context"
	"database/sql"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/hooks"
)

// Use changes db itself, because the transactions of the project need this as well.
func Use(db *gorm.DB) {
	_ = db.Use(guard{}) // the only error is that it was there already
	if db.Dialector.Name() != "sqlite" {
		return
	}
	switch open := db.ConnPool.(type) {
	case *sql.DB:
		db.ConnPool = pool{open}
		db.Statement.ConnPool = db.ConnPool
	case *gorm.PreparedStmtDB:
		inside, ok := open.ConnPool.(*sql.DB)
		if !ok {
			return
		}
		open.ConnPool = pool{inside}
	default:
		return
	}
	mark := func(save *gorm.DB) {
		save.Statement.Context = context.WithValue(save.Statement.Context, singleSave{}, true)
	}
	const begin, name = "gorm:begin_transaction", "gotail:single_save"
	on := db.Callback()
	_ = on.Create().Before(begin).Register(name, mark)
	_ = on.Update().Before(begin).Register(name, mark)
	_ = on.Delete().Before(begin).Register(name, mark)
}

// singleSave is in the context of a transaction that GORM has begun by itself.
type singleSave struct{}

type pool struct{ *sql.DB }

func (p pool) GetDBConn() (*sql.DB, error) { return p.DB, nil }

func (p pool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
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
	return &transaction{tx, conn}, nil
}

type transaction struct {
	*sql.Tx
	conn *sql.Conn // the same that Tx has
}

func (t *transaction) Commit() error {
	defer t.conn.Close()
	err := t.Tx.Commit()
	if err != nil {
		_, _ = t.conn.ExecContext(context.Background(), "ROLLBACK") // which fails when SQLite has done it by itself
	}
	return err
}

func (t *transaction) Rollback() error {
	defer t.conn.Close()
	return t.Tx.Rollback()
}

// ErrorOf returns the error of a save or a deletion that is over. When a method of the model has refused it, such as BeforeSave, that is a
// hooks.Refusal: an editor gets to read what it says.
func ErrorOf(done *gorm.DB) error {
	if _, byMethod := done.InstanceGet(refused); byMethod && done.Error != nil {
		return &hooks.Refusal{Err: done.Error}
	}
	return done.Error
}

const refused = "gotail:refused"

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
				if isMethod && before == nil && save.Error != nil {
					save.InstanceSet(refused, true)
				}
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
