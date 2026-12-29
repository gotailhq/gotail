package trash

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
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
func Read(q *gorm.DB) (Table, error) { return read(q, func(column) bool { return true }) }

func read(q *gorm.DB, isWanted func(c column) bool) (t Table, err error) {
	t.Name = q.Statement.Table
	if q.Statement.Model != nil {
		if err := q.Statement.Parse(q.Statement.Model); err != nil {
			return t, err
		}
		t.Name = cmp.Or(t.Name, q.Statement.Schema.Table) // which may have a schema of PostgreSQL before it: shop.docks
	}
	kinds, err := columnsOf(q, t.Name)
	kinds = slices.DeleteFunc(kinds, func(c column) bool { return !isWanted(c) })
	if err != nil || len(kinds) == 0 {
		return t, err
	}
	for _, c := range kinds {
		t.Columns = append(t.Columns, c.Name)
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
			if strings.HasPrefix(kinds[i].Type, "json") {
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

type column struct {
	Name, Type string
	IsKey      bool // a part of the primary key
}

// columnsOf returns the columns that one can write to, and none for a table that is not there.
func columnsOf(db *gorm.DB, table string) (columns []column, err error) {
	db = db.Session(&gorm.Session{NewDB: true})
	query := "SELECT name, lower(type) AS type, pk > 0 AS is_key FROM pragma_table_xinfo(?) WHERE hidden = 0"
	if isPostgres(db) {
		query = "SELECT attname AS name, format_type(atttypid, NULL) AS type, " +
			"EXISTS (SELECT FROM pg_index WHERE indrelid = attrelid AND indisprimary AND attnum = ANY (indkey)) AS is_key FROM pg_attribute " +
			"WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped AND attgenerated = '' ORDER BY attnum"
		table = db.Statement.Quote(table)
	}
	if err := db.Raw(query, table).Scan(&columns).Error; err != nil {
		return nil, fmt.Errorf("trash: listing the columns of %s: %w", table, err)
	}
	return columns, nil
}

// Refused is an error that one of the rows is to blame for.
type Refused struct {
	Row int
	Err error
}

func (r *Refused) Error() string { return r.Err.Error() }
func (r *Refused) Unwrap() error { return r.Err }

// Try puts the rows back, all or none, without the columns that are gone by now. model is the struct that reads one. It may be nil.
func (t Table) Try(tx *gorm.DB, model any) error {
	return tx.Transaction(func(tx *gorm.DB) error { // PostgreSQL goes on only after a savepoint
		if err := t.insert(tx, ""); err != nil || model == nil {
			return err
		}
		return t.readBack(tx, model)
	})
}

// WriteAll puts back rows that may refer to each other, and returns those that the database refuses. model gives the struct for a table.
func WriteAll(tx *gorm.DB, left []Table, model func(table string) any) []Table {
	for _, inParts := range []bool{false, true} { // which takes a statement for each row, so only when whole tables get no further
		for before := -1; count(left) != before; {
			before = count(left)
			var refused []Table
			for _, t := range left {
				if inParts {
					t = t.writeParts(tx, model(t.Name))
				} else if t.Try(tx, model(t.Name)) == nil {
					continue
				}
				if len(t.Rows) > 0 {
					refused = append(refused, t)
				}
			}
			left = refused
		}
	}
	return left
}

// writeParts returns t with the rows that the database refuses.
func (t Table) writeParts(tx *gorm.DB, model any) Table {
	if len(t.Rows) == 0 || t.Try(tx, model) == nil {
		t.Rows = nil
	} else if half := len(t.Rows) / 2; half > 0 {
		first, second := t, t
		first.Rows, second.Rows = t.Rows[:half], t.Rows[half:]
		first, second = first.writeParts(tx, model), second.writeParts(tx, model)
		if len(second.Rows) < len(t.Rows)-half { // the first may have waited for these
			first = first.writeParts(tx, model)
		}
		t.Rows = slices.Concat(first.Rows, second.Rows)
	}
	return t
}

// Write puts the rows back when all that they refer to is there, or was deleted meanwhile. A row is called what, such as "page". An
// error says whether a value is taken, or no longer fits its field.
func (t Table) Write(tx *gorm.DB, model any, what string) error {
	err := t.Try(tx, model)
	if err == nil || model == nil {
		return err
	}
	if isChanged, notYet := t.Prepare(tx, t); notYet != nil {
		return notYet
	} else if isChanged {
		if err = t.Try(tx, model); err == nil {
			return nil
		}
	}
	for i := range t.Rows {
		value := func(column string) any { return t.get(i, column).Any() }
		if taken := unique.CheckStored(tx.Table(t.Name), model, value, what); taken != nil {
			return &Refused{i, taken}
		}
	}
	var refused interface{ SQLState() string }
	if errors.Is(err, errUnreadable) || errors.As(err, &refused) && strings.HasPrefix(refused.SQLState(), "22") {
		logs.Default().Warn("gotail trash: a value no longer fits its field", "table", t.Name, "error", err)
		return refusal.New("This cannot be restored: one of its fields has another type now, and the old value does not fit.")
	}
	if refused != nil && (refused.SQLState() == "23502" || refused.SQLState() == "23514") || strings.Contains(err.Error(), "NOT NULL constraint failed") || strings.Contains(err.Error(), "CHECK constraint failed") {
		logs.Default().Warn("gotail trash: a field has a rule that it did not have before", "table", t.Name, "error", err)
		return refusal.New("This cannot be restored: one of its fields has a new rule, and the old value breaks it.")
	}
	return err
}

// Prepare is for rows that the database has refused. It takes out what is gone for good, except for what is in toCome, and reports whether
// there was anything like that. An error names what is only in the trash bin.
func (t Table) Prepare(tx *gorm.DB, toCome ...Table) (isChanged bool, err error) {
	all, err := t.whatIsGone(tx, toCome...)
	if err != nil {
		return false, nil // the database has said why it refuses the rows
	}
	title, err := inTrash(tx, all)
	if title != "" {
		err = refusal.New("This refers to “%s”, which is in the trash bin as well. Restore that first.", title)
	}
	return err == nil && t.without(tx, all), err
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
	var names, kinds []string
	for i, name := range t.Columns {
		if at := slices.IndexFunc(now, func(c column) bool { return c.Name == name }); at >= 0 {
			kept, names, kinds = append(kept, i), append(names, tx.Statement.Quote(name)), append(kinds, now[at].Type)
		}
	}
	if len(kept) == 0 {
		return refusal.New("The table %s is not there any more, so this cannot be restored.", t.Name)
	}
	into := "INSERT INTO " + tx.Statement.Quote(t.Name) + " (" + strings.Join(names, ", ") + ") VALUES "
	row := "( ?" + strings.Repeat(", ?", len(kept)-1) + ")"           // without the space, GORM writes NULL for an empty []byte
	for rows := range slices.Chunk(t.Rows, max(1, 1_000/len(kept))) { // SQLite is slow with more
		var values []any
		for _, r := range rows {
			for at, i := range kept {
				values = append(values, r[i].For(kinds[at]))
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

// Change lets change work on each row, by the names of the columns.
func (t *Table) Change(change func(row map[string]stored.Value)) {
	columns := map[string]bool{}
	rows := make([]map[string]stored.Value, len(t.Rows))
	for i, values := range t.Rows {
		rows[i] = make(map[string]stored.Value, len(values))
		for at, name := range t.Columns {
			rows[i][name] = values[at]
		}
		change(rows[i])
		for name := range rows[i] {
			columns[name] = true
		}
	}
	t.Columns = slices.Sorted(maps.Keys(columns))
	for i, row := range rows {
		t.Rows[i] = make([]stored.Value, len(t.Columns))
		for at, name := range t.Columns {
			t.Rows[i][at] = row[name]
		}
	}
}
