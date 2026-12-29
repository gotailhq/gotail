// Package cleancommit gives the lock of SQLite back when a COMMIT has failed, and lets every transaction wait for the lock at its start.
//
// SQLite refuses at once to write in a transaction that has read something before, when somebody else has saved since. So one that may
// write takes the lock when it begins. The small one that GORM puts around every save does not: it writes first, and a hook of the
// project, which runs inside of it, may save something with another handle.
//
// A COMMIT waits until nobody reads, and gives up after a while. SQLite keeps the transaction then, for another try, and with it a lock
// that nobody else gets past. database/sql takes the transaction for over and hands the connection to the next one, so the site would stand
// still until it is started again.
package cleancommit

import (
	"context"
	"database/sql"

	"gorm.io/gorm"
)

// Use changes db itself, because the transactions of the project need this as well.
func Use(db *gorm.DB) {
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
