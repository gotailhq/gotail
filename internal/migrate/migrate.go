// Package migrate creates and updates tables, by one server at a time.
package migrate

import (
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const startLock = 0x676f7461696c // "gotail"

// OneAtATime runs fn alone on a PostgreSQL database. A pool of one connection has none to lock.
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

// Tables is GORM's AutoMigrate, but with the types of columnType.
func Tables(db *gorm.DB, models ...any) error {
	if db.Statement.Table != "" { // GORM would look for the related models under that name
		db = db.Session(&gorm.Session{})
		db.IgnoreRelationshipsWhenMigrating = true
	}
	for _, model := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.ParseWithSpecialTableName(model, db.Statement.Table); err != nil {
			return err
		}
		for _, f := range stmt.Schema.Fields {
			f.DataType = columnType(f, db.Dialector.Name() == "postgres")
		}
	}
	return db.AutoMigrate(models...)
}

// sizedType matches types whose size GORM misreads: it would change them at every start.
var sizedType = regexp.MustCompile(`(?i)^(decimal|numeric|char) *\( *(\d+) *(?:, *(\d+) *)?\)$`)

// columnType leaves the time zone off a typed date or time, or PostgreSQL would shift it.
func columnType(f *schema.Field, postgres bool) schema.DataType {
	kind := f.DataType
	switch tag := strings.TrimSpace(f.Tag.Get("gotail")); {
	case kind == schema.Time && tag == "date":
		return "date"
	case kind == schema.Time && tag == "time":
		return "timestamp"
	case kind == schema.Float && f.Precision > 0 && postgres:
		kind = schema.DataType(fmt.Sprintf("numeric(%d,%d)", f.Precision, f.Scale))
	}
	size := sizedType.FindStringSubmatch(string(kind))
	switch {
	case size == nil:
		return kind
	case !postgres && !strings.EqualFold(size[1], "char"):
		return schema.DataType(size[1]) // SQLite takes no notice of the size
	case !postgres:
		return kind
	case strings.EqualFold(size[1], "char"):
		return schema.DataType("bpchar(" + size[2] + ")") // its own name for char
	case size[3] == "":
		size[3] = "0"
	}
	return schema.DataType("numeric(" + size[2] + "," + size[3] + ")")
}
