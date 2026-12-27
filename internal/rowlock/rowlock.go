// Package rowlock runs a transaction that is the only one changing some rows.
package rowlock

import (
	"database/sql"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Transaction locks the rows, in their order if they have one, and runs fn. column is any number that they have.
func Transaction(db *gorm.DB, rows func(tx *gorm.DB) *gorm.DB, column string, fn func(tx *gorm.DB) error) error {
	if db.Dialector.Name() == "postgres" {
		return db.Transaction(func(tx *gorm.DB) error {
			var locked []int64
			if err := rows(tx).Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Pluck(column, &locked).Error; err != nil {
				return err
			}
			return fn(tx)
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}) // waiting for the rows needs this level
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// It starts with a write: SQLite refuses one that reads first, when another has saved since.
		if err := rows(tx).UpdateColumn(column, gorm.Expr("?", clause.Column{Name: column})).Error; err != nil {
			return err
		}
		return fn(tx)
	})
}

func ByID(db *gorm.DB, model any, id uint, fn func(tx *gorm.DB) error) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	key := stmt.Schema.PrioritizedPrimaryField.DBName
	return Transaction(db, func(tx *gorm.DB) *gorm.DB { return tx.Model(model).Where(clause.Eq{Column: key, Value: id}) }, key, fn)
}
