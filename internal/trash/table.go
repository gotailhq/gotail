package trash

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gorm.io/gorm"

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
			if row[i], err = stored.Of(v); err != nil {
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

// jsonColumns returns those where PostgreSQL takes nothing but JSON.
func jsonColumns(db *gorm.DB, table string) (names []string, err error) {
	if !isPostgres(db) {
		return nil, nil
	}
	db = db.Session(&gorm.Session{NewDB: true})
	query := "SELECT attname FROM pg_attribute WHERE attrelid = to_regclass(?) AND atttypid = 'jsonb'::regtype"
	return names, db.Raw(query, db.Statement.Quote(table)).Scan(&names).Error
}

// Write puts the rows back, without the columns that are gone by now. If a value is taken, the
// error names it by the fields of model, which may be nil. A row is called what, such as "page".
func (t Table) Write(tx *gorm.DB, model any, what string) error {
	err := tx.Transaction(func(tx *gorm.DB) error { return t.insert(tx, "") }) // PostgreSQL goes on only after a savepoint
	if err == nil || model == nil {
		return err
	}
	for i := range t.Rows {
		value := func(column string) any { return t.get(i, column).Any() }
		if taken := unique.CheckStored(tx.Table(t.Name), model, value, what); taken != nil {
			return taken
		}
	}
	return err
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
	onlyJSON, err := jsonColumns(tx, t.Name)
	if err != nil {
		return err
	}
	into := "INSERT INTO " + tx.Statement.Quote(t.Name) + " (" + strings.Join(names, ", ") + ") VALUES "
	row := "( ?" + strings.Repeat(", ?", len(kept)-1) + ")"           // without the space, GORM writes NULL for an empty []byte
	for rows := range slices.Chunk(t.Rows, max(1, 1_000/len(kept))) { // SQLite is slow with more
		var values []any
		for _, r := range rows {
			for _, i := range kept {
				value := r[i].Any()
				if text, ok := value.(string); ok && slices.Contains(onlyJSON, t.Columns[i]) && !json.Valid([]byte(text)) {
					written, _ := json.Marshal(text) // it was a text before its field got blocks
					value = string(written)
				}
				values = append(values, value)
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
