// Package migrate creates and updates tables, by one server at a time.
package migrate

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const startLock int64 = 0x676f7461696c // "gotail"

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

// Tables is GORM's AutoMigrate, but with the types of columnType, and new rows get new ids.
func Tables(db *gorm.DB, models ...any) error {
	postgres := db.Dialector.Name() == "postgres"
	var schemas []*schema.Schema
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
			f.DataType = columnType(f, postgres)
		}
		if postgres {
			if err := textToJSON(db, stmt.Schema); err != nil {
				return err
			}
		}
		schemas = append(schemas, stmt.Schema)
	}
	before, err := indexesAndTriggers(db)
	if err != nil {
		return err
	}
	ids, err := lastIDs(db)
	if err != nil {
		return err
	}
	if err := db.AutoMigrate(models...); err != nil {
		return err
	}
	if err := errors.Join(bringBack(db, before), keepLastIDs(db, ids)); err != nil || !postgres || db.Statement.Table != "" {
		return err
	}
	for _, s := range schemas {
		if err := raiseSequence(db, s); err != nil {
			return err
		}
	}
	return nil
}

// indexesAndTriggers returns the SQL behind those of an SQLite database, by their names.
func indexesAndTriggers(db *gorm.DB) (map[string]string, error) {
	if db.Dialector.Name() != "sqlite" {
		return nil, nil
	}
	var rows []struct{ Name, SQL string }
	err := db.Raw("SELECT name, sql FROM sqlite_master WHERE type IN ('index', 'trigger') AND sql IS NOT NULL").Scan(&rows).Error
	found := map[string]string{}
	for _, row := range rows {
		found[row.Name] = row.SQL
	}
	return found, err
}

// bringBack makes again what got lost when GORM replaced a table by a changed copy.
func bringBack(db *gorm.DB, before map[string]string) error {
	now, err := indexesAndTriggers(db)
	for name, sql := range before {
		if _, there := now[name]; !there && err == nil {
			err = db.Exec(sql).Error
		}
	}
	return err
}

// lastIDs returns the last ID that each table of an SQLite database has given away.
func lastIDs(db *gorm.DB) (map[string]int64, error) {
	last := map[string]int64{}
	if db.Dialector.Name() != "sqlite" || !db.Migrator().HasTable("sqlite_sequence") {
		return last, nil
	}
	var rows []struct {
		Name string
		Seq  int64
	}
	err := db.Raw("SELECT name, seq FROM sqlite_sequence").Scan(&rows).Error
	for _, row := range rows {
		last[row.Name] = row.Seq
	}
	return last, err
}

// keepLastIDs is for a table that GORM has replaced: the copy counts on from its last row. What was
// deleted after that may still come back from the trash bin, under its old ID.
func keepLastIDs(db *gorm.DB, before map[string]int64) error {
	now, err := lastIDs(db)
	for table, last := range before {
		if err == nil && now[table] < last {
			err = errors.Join(
				db.Exec("DELETE FROM sqlite_sequence WHERE name = ?", table).Error,
				db.Exec("INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)", table, last).Error,
			)
		}
	}
	return err
}

// textToJSON keeps what is in a text column that is JSON now. PostgreSQL would refuse it.
func textToJSON(db *gorm.DB, s *schema.Schema) error {
	if !slices.ContainsFunc(s.Fields, func(f *schema.Field) bool { return f.DataType == "jsonb" }) {
		return nil
	}
	var texts []string
	err := db.Raw("SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() "+
		"AND table_name = ? AND data_type IN ('text', 'character varying')", s.Table).Scan(&texts).Error
	for _, f := range s.Fields {
		if err != nil {
			return err
		}
		if f.DataType == "jsonb" && !f.IgnoreMigration && slices.Contains(texts, f.DBName) {
			column := db.Statement.Quote(f.DBName)
			err = db.Exec("ALTER TABLE " + db.Statement.Quote(s.Table) + " ALTER COLUMN " + column + " TYPE jsonb USING to_jsonb(" + column + ")").Error
		}
	}
	return err
}

// raiseSequence is for rows that were copied with their ids, which PostgreSQL does not count.
func raiseSequence(db *gorm.DB, s *schema.Schema) error {
	id := s.PrioritizedPrimaryField
	if id == nil || !id.AutoIncrement {
		return nil
	}
	table, column := db.Statement.Quote(s.Table), db.Statement.Quote(id.DBName)
	return db.Exec("SELECT setval(seq, top) FROM (SELECT pg_get_serial_sequence(?, ?)::regclass AS seq, "+
		"(SELECT max("+column+") FROM "+table+") AS top) ids WHERE top > coalesce(pg_sequence_last_value(seq), 0)",
		table, id.DBName).Error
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
