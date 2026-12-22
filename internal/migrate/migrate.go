// Package migrate creates and updates the tables of models.
package migrate

import (
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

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
