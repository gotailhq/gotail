package migrate

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// Day is a field that had a date and a time before and has only the day or the time of day now, or the other way round. Those two are
// in UTC, a day at midnight, but a date with a time belongs to the time zone of the server. Taken over as they are, all would move by the
// hours between the two.
type Day struct {
	Column   string
	Was, Is  string // date, time or datetime, as formfield.DateMode has it
	HasZones bool   // SQLite keeps the zone of every value: only what somebody has typed as a time of day is in UTC
}

// aTimeOfDay is "timestamp" for PostgreSQL. The number says that the column is one of ours: another program may have made one without.
const aTimeOfDay = "timestamp(5)"

// typedOn is the day that a form gives to a time of day, see parseTime in internal/admin.
const typedOn = "2000-01-01"

// Of returns what the field has now for t, which it had before.
func (d Day) Of(t time.Time) time.Time {
	if t.Year() <= 1 {
		return t // nobody has filled it in
	}
	is := time.UTC
	if d.Is == "datetime" {
		is = time.Local
	}
	switch d.Was {
	case "datetime":
		t = t.Local()
	case "date":
		t = t.UTC()
	case "time": // the hours are right in whatever zone it was read
		if d.HasZones && t.Format(time.DateOnly) != typedOn {
			return t
		}
	}
	if d.Was == "date" || d.Is == "date" {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, is)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), is)
}

// days gives the columns of such fields their new type, together with what is in them.
func days(db *gorm.DB, model any, s *schema.Schema) (found []Day, err error) {
	postgres, table := db.Dialector.Name() == "postgres", db.Statement.Quote(s.Table)
	query, of := "SELECT name, lower(type) AS type FROM pragma_table_info(?)", s.Table
	if postgres {
		query, of = "SELECT attname AS name, format_type(atttypid, atttypmod) AS type FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped", table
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
		d, column := Day{Column: c.Name, Is: formfield.DateMode(f.Tag)}, db.Statement.Quote(c.Name)
		isMoment := strings.HasPrefix(c.Type, "timestamp") && strings.HasSuffix(c.Type, " with time zone")
		switch now := map[string]string{"date": "date", "time": "timestamp", "datetime": string(schema.Time)}; {
		case !strings.HasPrefix(string(f.DataType), now[d.Is]): // a type that the project has chosen itself
			continue
		case d.Is == "date" && (c.Type == "datetime" || isMoment),
			d.Is == "time" && isMoment: // on SQLite every value has its zone, and with it the hours that somebody has typed
			d.Was = "datetime"
		case postgres && d.Is == "time" && c.Type == "timestamp without time zone": // made by v0.1.2 or before, see aTimeOfDay
			_ = db.Transaction(func(tx *gorm.DB) error { // PostgreSQL refuses it when a view uses the column
				return tx.Exec("ALTER TABLE " + table + " ALTER COLUMN " + column + " TYPE " + aTimeOfDay).Error
			})
			continue
		case d.Is == "datetime" && c.Type == "date":
			d.Was = "date"
		case d.Is == "datetime" && strings.HasPrefix(c.Type, "timestamp") && !isMoment:
			if isOne, err := wasTimeOfDay(db, table, column, c.Type); err != nil {
				return nil, err
			} else if !isOne {
				continue
			}
			d.Was, d.HasZones = "time", !postgres
		case d.Is == "datetime" && aText.MatchString(strings.Replace(c.Type, "character varying", "varchar", 1)):
			if err := withZones(db, table, column); err != nil {
				return nil, err
			}
			continue
		default:
			continue
		}
		change := func(kind, using string) error {
			if !postgres { // it does not touch what is in it
				return db.Migrator().AlterColumn(model, c.Name)
			}
			return db.Exec("ALTER TABLE " + table + " ALTER COLUMN " + column + " TYPE " + kind + " USING " + using).Error
		}
		if d.Is == "datetime" {
			err = change("timestamptz", column+"::timestamp AT TIME ZONE 'UTC'")
		}
		if err == nil {
			err = d.inTable(db, table, column, postgres)
		}
		if err == nil && d.Is != "datetime" {
			err = change(string(f.DataType), "("+column+" AT TIME ZONE 'UTC')::"+string(f.DataType))
		}
		if err != nil {
			return nil, err
		}
		found = append(found, d)
	}
	return found, nil
}

// withZones gives the zone of the server to the dates in a text column that is to have moments. Databases would take them for UTC.
func withZones(db *gorm.DB, table, column string) error {
	var texts []string
	if err := db.Raw("SELECT DISTINCT " + column + " FROM " + table + " WHERE " + column + " LIKE '____-__-__%'").Scan(&texts).Error; err != nil {
		return err
	}
	for _, text := range texts {
		for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
			t, err := time.ParseInLocation(layout, strings.TrimSpace(text), time.Local)
			if err != nil {
				continue
			}
			if err := db.Exec("UPDATE "+table+" SET "+column+" = ? WHERE "+column+" = ?", t.Format("2006-01-02 15:04:05.999999999-07:00"), text).Error; err != nil {
				return err
			}
			break
		}
	}
	return nil
}

// wasTimeOfDay is about a column without a time zone. In the table of a page type nothing else can be the reason, and on SQLite only what
// was typed as a time of day is changed, see Of. In others it may be from another program, unless its type or everything in it says
// something else.
func wasTimeOfDay(db *gorm.DB, table, column, kind string) (isOne bool, err error) {
	if db.Dialector.Name() != "postgres" || db.Statement.Table != "" || strings.HasPrefix(kind, aTimeOfDay) {
		return true, nil
	}
	text := "CAST(" + column + " AS text)"
	return isOne, db.Raw("SELECT coalesce(bool_and("+text+" LIKE ?), false) FROM "+table+" WHERE "+text+" NOT LIKE '0001-01-01%'", typedOn+"%").Scan(&isOne).Error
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
			if postgres { // it has the zone of the connection, and days has put it into UTC
				one.At = one.At.UTC()
			}
			cases.WriteString(" WHEN ? THEN " + value)
			args, was[i] = append(args, one.Was, d.Of(one.At)), one.Was
		}
		if err := db.Exec("UPDATE "+table+" SET "+column+" = CASE CAST("+column+" AS text)"+cases.String()+" END WHERE CAST("+column+" AS text) IN ?", append(args, was)...).Error; err != nil {
			return err
		}
	}
	return nil
}
