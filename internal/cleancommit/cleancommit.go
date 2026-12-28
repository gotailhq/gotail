// Package cleancommit gives the lock of SQLite back when a COMMIT has failed.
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
		if inside, ok := open.ConnPool.(*sql.DB); ok {
			open.ConnPool = pool{inside}
		}
	}
}

type pool struct{ *sql.DB }

func (p pool) GetDBConn() (*sql.DB, error) { return p.DB, nil }

func (p pool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	conn, err := p.Conn(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, opts)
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
