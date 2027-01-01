// Package rowlock runs a transaction that is the only one changing some rows.
package rowlock

import (
	"database/sql"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/instead"
)

var readCommitted = &sql.TxOptions{Isolation: sql.LevelReadCommitted} // on PostgreSQL, waiting for a lock needs this level

// Transaction locks the rows, in their order if they have one, and runs fn. column is any that they have.
func Transaction(db *gorm.DB, rows func(tx *gorm.DB) *gorm.DB, column string, fn func(tx *gorm.DB) error) error {
	if db.Dialector.Name() == "postgres" {
		return db.Transaction(func(tx *gorm.DB) error {
			var locked []int64
			if err := rows(tx).Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("1").Scan(&locked).Error; err != nil {
				return err
			}
			return fn(tx)
		}, readCommitted)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// It starts with a write: SQLite refuses one that reads first, when another has saved since.
		if err := rows(instead.Own(tx)).UpdateColumn(column, gorm.Expr("?", clause.Column{Name: column})).Error; err != nil {
			return err
		}
		return fn(tx)
	})
}

// Reading is for what such a transaction reads then. PostgreSQL also finds a row that was in the trash bin when the others were locked, and
// that somebody has brought back since: this locks it as well.
func Reading(tx *gorm.DB) *gorm.DB {
	if tx.Dialector.Name() != "postgres" {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})
}

func ByID(db *gorm.DB, model any, id uint, fn func(tx *gorm.DB) error) error {
	_, key, err := tableOf(db, model)
	if err != nil {
		return err
	}
	return Transaction(db, func(tx *gorm.DB) *gorm.DB { return tx.Model(model).Where(clause.Eq{Column: key, Value: id}) }, key, fn)
}

// Table locks the whole table of model, for a row that may not be there yet.
func Table(db *gorm.DB, model any, fn func(tx *gorm.DB) error) error {
	table, key, err := tableOf(db, model)
	if err != nil {
		return err
	}
	if db.Name() == "postgres" {
		// And not a row before that: whoever is writing one has the table already, and would wait for the row.
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("LOCK TABLE ? IN SHARE ROW EXCLUSIVE MODE", clause.Table{Name: table}).Error; err != nil {
				return err
			}
			return fn(tx)
		}, readCommitted)
	}
	return Transaction(db, func(tx *gorm.DB) *gorm.DB { return tx.Model(model).Where("1 = 1") }, key, fn)
}

func tableOf(db *gorm.DB, model any) (table, key string, err error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return "", "", err
	}
	return stmt.Table, stmt.Schema.PrioritizedPrimaryField.DBName, nil
}
