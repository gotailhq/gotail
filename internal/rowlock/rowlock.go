// Package rowlock runs a transaction that is the only one changing some rows.
package rowlock

import (
	"database/sql"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Transaction starts with a write to column: SQLite refuses one that reads first, when another has saved since.
func Transaction(db *gorm.DB, rows func(tx *gorm.DB) *gorm.DB, column string, fn func(tx *gorm.DB) error) error {
	var opts []*sql.TxOptions
	if db.Dialector.Name() == "postgres" { // waiting for the rows needs this level
		opts = append(opts, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := rows(tx).UpdateColumn(column, gorm.Expr("?", clause.Column{Name: column})).Error; err != nil {
			return err
		}
		return fn(tx)
	}, opts...)
}

func ByID(db *gorm.DB, model any, id uint, fn func(tx *gorm.DB) error) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	key := stmt.Schema.PrioritizedPrimaryField.DBName
	return Transaction(db, func(tx *gorm.DB) *gorm.DB { return tx.Model(model).Where(clause.Eq{Column: key, Value: id}) }, key, fn)
}
