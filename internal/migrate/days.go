package migrate

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// Day is a field that had a date and a time before and has only the day now, or the other way round. A day is midnight in UTC, but
// a date with a time belongs to the time zone of the server. Taken over as they are, both would move by the hours between the two.
type Day struct {
	Column string
	IsDay  bool // now
}

// Of returns what the field has now for t, which it had before.
func (d Day) Of(t time.Time) time.Time {
	if t.Year() <= 1 {
		return t // nobody has filled it in
	}
	was, is := time.UTC, time.Local
	if d.IsDay {
		was, is = is, was
	}
	year, month, day := t.In(was).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, is)
}

// days gives the columns of such fields their new type, together with what is in them.
func days(db *gorm.DB, model any, s *schema.Schema) (found []Day, err error) {
	postgres, table := db.Dialector.Name() == "postgres", db.Statement.Quote(s.Table)
	query, of := "SELECT name, lower(type) AS type FROM pragma_table_info(?)", s.Table
	if postgres {
		query, of = "SELECT attname AS name, format_type(atttypid, NULL) AS type FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped", table
	}
	var columns []struct{ Name, Type string }
	if err := db.Raw(query, of).Scan(&columns).Error; err != nil {
		return nil, err
	}
	for _, c := range columns {
		f := s.FieldsByDBName[c.Name]
		if f == nil || f.IgnoreMigration || f.GORMDataType != schema.Time {
			continue
		}
		d := Day{c.Name, f.DataType == "date"}
		hadTime := c.Type == "datetime" || c.Type == "timestamp with time zone"
		if mode := formfield.DateMode(f.Tag); d.IsDay != (mode == "date") || mode == "time" || !(d.IsDay && hadTime || !d.IsDay && f.DataType == schema.Time && c.Type == "date") {
			continue
		}
		column := db.Statement.Quote(c.Name)
		change := func(kind, using string) error {
			if !postgres { // it does not touch what is in it
				return db.Migrator().AlterColumn(model, c.Name)
			}
			return db.Exec("ALTER TABLE " + table + " ALTER COLUMN " + column + " TYPE " + kind + " USING " + using).Error
		}
		if !d.IsDay {
			err = change("timestamptz", column+"::timestamp AT TIME ZONE 'UTC'")
		}
		if err == nil {
			err = d.inTable(db, table, column, postgres)
		}
		if d.IsDay && err == nil {
			err = change("date", "("+column+" AT TIME ZONE 'UTC')::date")
		}
		if err != nil {
			return nil, err
		}
		found = append(found, d)
	}
	return found, nil
}

func (d Day) inTable(db *gorm.DB, table, column string, postgres bool) error {
	var all []struct {
		Was string
		At  time.Time
	}
	if err := db.Raw("SELECT DISTINCT CAST(" + column + " AS text) AS was, " + column + " AS at FROM " + table + " WHERE " + column + " IS NOT NULL").Scan(&all).Error; err != nil {
		return err
	}
	value := "?"
	if postgres {
		value = "CAST(? AS timestamptz)"
	}
	for some := range slices.Chunk(all, 300) {
		var cases strings.Builder
		var args []any
		was := make([]string, len(some))
		for i, one := range some {
			cases.WriteString(" WHEN ? THEN " + value)
			args, was[i] = append(args, one.Was, d.Of(one.At)), one.Was
		}
		if err := db.Exec("UPDATE "+table+" SET "+column+" = CASE CAST("+column+" AS text)"+cases.String()+" END WHERE CAST("+column+" AS text) IN ?", append(args, was)...).Error; err != nil {
			return err
		}
	}
	return nil
}
