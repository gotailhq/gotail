package migrate

import (
	"gorm.io/gorm"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

// withoutComments keeps GORM from asking PostgreSQL for the comment of every column at every start, one after the other. That is a third of
// all that a start asks, and hardly any field has one: gorm:"comment:...".
func withoutComments(db *gorm.DB) *gorm.DB {
	if db.Dialector.Name() != "postgres" {
		return db
	}
	db = db.Session(&gorm.Session{})
	config := *db.Config
	config.Dialector = quiet{db.Dialector}
	db.Config = &config
	return db
}

type quiet struct{ gorm.Dialector }

func (q quiet) Migrator(db *gorm.DB) gorm.Migrator {
	return quietMigrator{q.Dialector.Migrator(db), db}
}

func (q quiet) SavePoint(tx *gorm.DB, name string) error {
	return q.Dialector.(gorm.SavePointerDialectorInterface).SavePoint(tx, name)
}

func (q quiet) RollbackTo(tx *gorm.DB, name string) error {
	return q.Dialector.(gorm.SavePointerDialectorInterface).RollbackTo(tx, name)
}

type quietMigrator struct {
	gorm.Migrator
	db *gorm.DB
}

// MigrateColumn is the one that PostgreSQL shares with other databases, for a field without a comment.
func (m quietMigrator) MigrateColumn(model any, field *schema.Field, column gorm.ColumnType) error {
	switch {
	case field.Comment != "":
		return m.Migrator.MigrateColumn(model, field, column)
	case field.PrimaryKey:
		return nil
	}
	return migrator.Migrator{Config: migrator.Config{DB: m.db, Dialector: m.db.Dialector, CreateIndexAfterCreateTable: true}}.MigrateColumn(model, field, column)
}
