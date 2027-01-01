package cleancommit

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"
)

// transaction is one that the project has begun, or GORM for a single save. It knows what has to come when it is over.
type transaction struct {
	*sql.Tx
	db   *sql.DB
	conn *sql.Conn // on SQLite the same that Tx has, or else nil

	mu      sync.Mutex
	later   []later
	dropped []later // by a step back to a savepoint
	marks   []mark
	shared  map[string]any
}

type later struct{ stored, undone func() }

// mark is a savepoint, and how much had to come later when it was made.
type mark struct {
	name string
	from int
}

// Knows reports whether somebody notices the end of the transaction behind pool.
func Knows(pool gorm.ConnPool) bool { return transactionOf(pool) != nil }

// Later runs stored when the transaction behind pool is stored, or undone when it is not. Both come when its connection is free again.
func Later(pool gorm.ConnPool, stored, undone func()) {
	t := transactionOf(pool)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.later = append(t.later, later{stored, undone})
}

// Shared is a value that all statements of the transaction behind pool have together.
func Shared(pool gorm.ConnPool, key string, first func() any) any {
	t := transactionOf(pool)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shared == nil {
		t.shared = map[string]any{}
	}
	if t.shared[key] == nil {
		t.shared[key] = first()
	}
	return t.shared[key]
}

func transactionOf(pool gorm.ConnPool) *transaction {
	for prepared, ok := pool.(*gorm.PreparedStmtTX); ok; prepared, ok = pool.(*gorm.PreparedStmtTX) {
		pool = prepared.Tx
	}
	t, _ := pool.(*transaction)
	return t
}

// GetDBConn is for the method DB of a handle.
func (t *transaction) GetDBConn() (*sql.DB, error) { return t.db, nil }

// SQLTx is for a project that gives the transaction to a library which knows nothing of GORM.
func (t *transaction) SQLTx() *sql.Tx { return t.Tx }

func (t *transaction) Commit() error {
	err := t.Tx.Commit()
	if t.conn != nil {
		if err != nil {
			_, _ = t.conn.ExecContext(context.Background(), "ROLLBACK") // which fails when SQLite has done it by itself
		}
		_ = t.conn.Close()
	}
	t.isOver(err == nil)
	return err
}

func (t *transaction) Rollback() error {
	err := t.Tx.Rollback()
	if t.conn != nil {
		_ = t.conn.Close()
	}
	t.isOver(false)
	return err
}

// isOver does nothing the second time, as in a Rollback that is deferred and comes after the Commit.
func (t *transaction) isOver(isStored bool) {
	t.mu.Lock()
	all, dropped := t.later, t.dropped
	t.later, t.dropped = nil, nil
	t.mu.Unlock()
	for _, l := range dropped {
		l.undone()
	}
	for _, l := range all {
		if isStored {
			l.stored()
		} else {
			l.undone()
		}
	}
}

// ExecContext notices the savepoints, which GORM makes for a transaction inside of another.
func (t *transaction) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	done, err := t.Tx.ExecContext(ctx, query, args...)
	if err == nil && len(args) == 0 && len(query) < 200 {
		words := strings.Fields(strings.ToLower(strings.TrimRight(query, "; ")))
		switch last := len(words) - 1; {
		case last < 1:
		case words[0] == "savepoint":
			t.mark(words[last])
		case words[0] == "release":
			t.release(words[last])
		case words[0] == "rollback" && slices.Contains(words, "to"):
			t.stepBack(words[last])
		}
	}
	return done, err
}

func (t *transaction) mark(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if last := len(t.marks) - 1; last >= 0 && t.marks[last] == (mark{name, len(t.later)}) {
		return
	}
	t.marks = append(t.marks, mark{name, len(t.later)})
}

// last is where the newest savepoint of that name is, or -1.
func (t *transaction) last(name string) int {
	for i := len(t.marks) - 1; i >= 0; i-- {
		if t.marks[i].name == name {
			return i
		}
	}
	return -1
}

func (t *transaction) release(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := t.last(name); i >= 0 {
		t.marks = t.marks[:i]
	}
}

func (t *transaction) stepBack(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := t.last(name); i >= 0 {
		from := t.marks[i].from
		t.dropped = append(t.dropped, t.later[from:]...)
		t.later, t.marks = t.later[:from:from], t.marks[:i+1]
	}
}
