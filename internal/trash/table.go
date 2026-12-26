package trash

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/internal/logs"
	"gotail.org/internal/refusal"
	"gotail.org/internal/stored"
	"gotail.org/internal/unique"
)

// Table is some rows of a table, without the columns that the database fills in by itself. On
// PostgreSQL every value is its text, which goes into a column of any type.
type Table struct {
	Name    string
	Columns []string
	Rows    [][]stored.Value
}

// Read reads the rows of q, which names its table with Table or Model.
func Read(q *gorm.DB) (t Table, err error) {
	if q.Statement.Model != nil {
		if err := q.Statement.Parse(q.Statement.Model); err != nil {
			return t, err
		}
	}
	t.Name = q.Statement.Table
	if t.Columns, err = columnsOf(q, t.Name); err != nil || len(t.Columns) == 0 {
		return t, err
	}
	withJSON, err := jsonColumns(q, t.Name)
	if err != nil {
		return t, err
	}
	exact := "+%s" // or the driver of SQLite makes a time of what is a text
	if isPostgres(q) {
		exact = "%s::text"
	}
	values := make([]string, len(t.Columns))
	for i, name := range t.Columns {
		values[i] = fmt.Sprintf(exact, q.Statement.Quote(name))
	}
	rows, err := q.Select(values).Rows()
	if err != nil {
		return t, fmt.Errorf("trash: reading %s: %w", t.Name, err)
	}
	defer rows.Close()
	read, into := make([]any, len(t.Columns)), make([]any, len(t.Columns))
	for i := range read {
		into[i] = &read[i]
	}
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return t, fmt.Errorf("trash: reading %s: %w", t.Name, err)
		}
		row := make([]stored.Value, len(read))
		for i, v := range read {
			if b, ok := v.([]byte); ok && b == nil {
				v = []byte{} // how SQLite reads an empty one: NULL is just nil
			}
			of := stored.Of
			if slices.Contains(withJSON, t.Columns[i]) {
				of = stored.OfJSON
			}
			if row[i], err = of(v); err != nil {
				return t, fmt.Errorf("trash: reading %s.%s: %w", t.Name, t.Columns[i], err)
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t, rows.Err()
}

func isPostgres(db *gorm.DB) bool { return db.Dialector.Name() == "postgres" }

// columnsOf returns the columns that one can write to, and none for a table that is not there.
func columnsOf(db *gorm.DB, table string) (names []string, err error) {
	db = db.Session(&gorm.Session{NewDB: true})
	query := "SELECT name FROM pragma_table_xinfo(?) WHERE hidden = 0"
	if isPostgres(db) {
		query = "SELECT attname FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped AND attgenerated = '' ORDER BY attnum"
		table = db.Statement.Quote(table)
	}
	if err := db.Raw(query, table).Scan(&names).Error; err != nil {
		return nil, fmt.Errorf("trash: listing the columns of %s: %w", table, err)
	}
	return names, nil
}

func jsonColumns(db *gorm.DB, table string) (names []string, err error) {
	db = db.Session(&gorm.Session{NewDB: true})
	query := "SELECT name FROM pragma_table_xinfo(?) WHERE type LIKE 'json%'"
	if isPostgres(db) {
		query = "SELECT attname FROM pg_attribute WHERE attrelid = to_regclass(?) AND atttypid IN ('jsonb'::regtype, 'json'::regtype)"
		table = db.Statement.Quote(table)
	}
	return names, db.Raw(query, table).Scan(&names).Error
}

// Write puts the rows back, without the columns that are gone by now. A row is called what, such as "page", and model is the
// struct that reads one. It may be nil. With it an error says whether a value is taken, or no longer fits its field.
func (t Table) Write(tx *gorm.DB, model any, what string) error {
	err := tx.Transaction(func(tx *gorm.DB) error { // PostgreSQL goes on only after a savepoint
		if err := t.insert(tx, ""); err != nil || model == nil {
			return err
		}
		return t.readBack(tx, model)
	})
	if err == nil || model == nil {
		return err
	}
	for i := range t.Rows {
		value := func(column string) any { return t.get(i, column).Any() }
		if taken := unique.CheckStored(tx.Table(t.Name), model, value, what); taken != nil {
			return taken
		}
	}
	var refused interface{ SQLState() string }
	if errors.Is(err, errUnreadable) || errors.As(err, &refused) && strings.HasPrefix(refused.SQLState(), "22") {
		logs.Default().Warn("gotail trash: a value no longer fits its field", "table", t.Name, "error", err)
		return refusal.New("This cannot be restored: one of its fields has another type now, and the old value does not fit.")
	}
	return err
}

var errUnreadable = errors.New("trash: nothing can read this row any more")

// readBack is for SQLite, which takes a text into a column for numbers.
func (t Table) readBack(tx *gorm.DB, model any) error {
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	id := stmt.Schema.PrioritizedPrimaryField
	if id == nil {
		return nil
	}
	ids := make([]any, len(t.Rows))
	for i := range ids {
		ids[i] = t.get(i, id.DBName).Any()
	}
	tx = tx.Session(&gorm.Session{SkipHooks: true, Logger: logger.Discard}).Unscoped()
	for some := range slices.Chunk(ids, 1_000) {
		rows := reflect.New(reflect.SliceOf(stmt.Schema.ModelType)).Interface()
		if err := tx.Table(t.Name).Where(tx.Statement.Quote(id.DBName)+" IN ?", some).Find(rows).Error; err != nil {
			return fmt.Errorf("%w: %w", errUnreadable, err)
		}
	}
	return nil
}

// WriteFree puts back only the rows whose places are still free.
func (t Table) WriteFree(tx *gorm.DB) error { return t.insert(tx, " ON CONFLICT DO NOTHING") }

func (t Table) insert(tx *gorm.DB, end string) error {
	now, err := columnsOf(tx, t.Name)
	if err != nil {
		return err
	}
	var kept []int
	var names []string
	for i, name := range t.Columns {
		if slices.Contains(now, name) {
			kept, names = append(kept, i), append(names, tx.Statement.Quote(name))
		}
	}
	if len(kept) == 0 {
		return refusal.New("The table %s is not there any more, so this cannot be restored.", t.Name)
	}
	withJSON, err := jsonColumns(tx, t.Name)
	if err != nil {
		return err
	}
	into := "INSERT INTO " + tx.Statement.Quote(t.Name) + " (" + strings.Join(names, ", ") + ") VALUES "
	row := "( ?" + strings.Repeat(", ?", len(kept)-1) + ")"           // without the space, GORM writes NULL for an empty []byte
	for rows := range slices.Chunk(t.Rows, max(1, 1_000/len(kept))) { // SQLite is slow with more
		var values []any
		for _, r := range rows {
			for _, i := range kept {
				values = append(values, r[i].For(slices.Contains(withJSON, t.Columns[i])))
			}
		}
		if err := tx.Exec(into+row+strings.Repeat(", "+row, len(rows)-1)+end, values...).Error; err != nil {
			return fmt.Errorf("trash: writing %s: %w", t.Name, err)
		}
	}
	return nil
}

func (t Table) get(i int, column string) stored.Value {
	if at := slices.Index(t.Columns, column); at >= 0 {
		return t.Rows[i][at]
	}
	return stored.Value{}
}

// Text returns the text in a column of row i.
func (t Table) Text(i int, column string) string {
	text, _ := t.get(i, column).Any().(string)
	return text
}

// ID returns the number in a column of row i.
func (t Table) ID(i int, column string) uint {
	id, _ := strconv.ParseUint(fmt.Sprint(t.get(i, column).Any()), 10, 64)
	return uint(id)
}

// Set changes a column of row i.
func (t Table) Set(i int, column string, v any) error {
	value, err := stored.Of(v)
	if at := slices.Index(t.Columns, column); at >= 0 {
		t.Rows[i][at] = value
	}
	return err
}
