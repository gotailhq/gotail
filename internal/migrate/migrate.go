// Package migrate creates and updates the tables of models.
package migrate

import (
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const startLock = 0x676f7461696c // "gotail"

// OneAtATime runs fn while no other server does so on the same PostgreSQL database: several
// may start together. The lock takes a connection of its own, so a pool of one goes without.
func OneAtATime(db *gorm.DB, fn func() error) error {
	pool, err := db.DB()
	if db.Dialector.Name() != "postgres" || err != nil || pool.Stats().MaxOpenConnections == 1 {
		return fn()
	}
	return db.Transaction(func(tx *gorm.DB) error {
		quiet := tx.Session(&gorm.Session{Logger: logger.Discard}) // waiting is no slow query
		if err := quiet.Exec("SELECT pg_advisory_xact_lock(?)", startLock).Error; err != nil {
			return err
		}
		return fn()
	})
}

// Tables is GORM's AutoMigrate, but a field tagged gotail:"date" or gotail:"time" gets a
// column without a time zone: PostgreSQL would move it to the zone of whoever reads it.
func Tables(db *gorm.DB, models ...any) error {
	for _, model := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.ParseWithSpecialTableName(model, db.Statement.Table); err != nil {
			return err
		}
		for _, f := range stmt.Schema.Fields {
			if f.DataType != schema.Time {
				continue
			}
			switch strings.TrimSpace(f.Tag.Get("gotail")) {
			case "date":
				f.DataType = "date"
			case "time":
				f.DataType = "timestamp"
			}
		}
	}
	return db.AutoMigrate(models...)
}
