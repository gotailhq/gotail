// Package migrate creates and updates tables, by one server at a time.
package migrate

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

const startLock int64 = 0x676f7461696c // "gotail"

// OneAtATime runs fn alone on a PostgreSQL database. A pool of one connection has none to lock.
func OneAtATime(db *gorm.DB, fn func() error) error {
	pool, err := db.DB()
	if db.Dialector.Name() != "postgres" || err != nil || pool.Stats().MaxOpenConnections == 1 {
		return fn()
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL idle_in_transaction_session_timeout = 0").Error; err != nil { // the work is done beside it
			return err
		}
		quiet := tx.Session(&gorm.Session{Logger: logger.Discard}) // waiting is no slow query
		if err := quiet.Exec("SELECT pg_advisory_xact_lock(?)", startLock).Error; err != nil {
			return err
		}
		return fn()
	})
}

// AllOrNothing runs fn in a transaction, so that a program that refuses to start leaves the tables as they were.
func AllOrNothing(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	if _, isRunning := db.Statement.ConnPool.(gorm.TxCommitter); isRunning || db.Dialector.Name() != "sqlite" {
		return db.Transaction(fn)
	}
	return onSQLite(db, fn)
}

func onSQLite(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return db.Connection(func(conn *gorm.DB) error {
		run := func(sql string) error { return conn.Session(&gorm.Session{NewDB: true}).Exec(sql).Error }
		var hasKeys bool
		if err := conn.Session(&gorm.Session{NewDB: true}).Raw("PRAGMA foreign_keys").Scan(&hasKeys).Error; err != nil {
			return err
		}
		if hasKeys { // a changed table is replaced by a copy, and would take along what refers to it
			_ = run("PRAGMA foreign_keys = OFF") // which does nothing in a transaction
			defer func() { _ = run("PRAGMA foreign_keys = ON") }()
		}
		// One that began with reading would be refused when somebody else has written since. This one waits for its turn.
		if err := run("BEGIN IMMEDIATE"); err != nil {
			return err
		}
		isOver := false
		defer func() {
			if !isOver {
				_ = run("ROLLBACK")
			}
		}()
		tx := conn.Session(&gorm.Session{Context: conn.Statement.Context})
		tx.Statement.ConnPool = begun{conn.Statement.ConnPool}
		if err := fn(tx); err != nil {
			return err
		}
		err := run("COMMIT")
		isOver = err == nil
		return err
	})
}

// begun is a transaction of SQLite that is running already. GORM makes savepoints in it.
type begun struct{ gorm.ConnPool }

func (begun) Commit() error   { return nil }
func (begun) Rollback() error { return nil }

// Tables is GORM's AutoMigrate, but with the types of columnType, and new rows get new ids.
func Tables(db *gorm.DB, models ...any) error {
	return AllOrNothing(db, func(tx *gorm.DB) error {
		_, err := tables(tx, models)
		return err
	})
}

// tables returns by the name of a table which fields of it have become a day, or were one.
func tables(db *gorm.DB, models []any) (changed map[string][]Day, err error) {
	postgres := db.Dialector.Name() == "postgres"
	changed = map[string][]Day{}
	var schemas []*schema.Schema
	var wereJSON []func() error   // for columns of SQLite
	if db.Statement.Table != "" { // GORM would look for the related models under that name
		db = db.Session(&gorm.Session{})
		db.IgnoreRelationshipsWhenMigrating = true
	}
	if !postgres { // GORM replaces a table by a changed copy. That would be an error when a view uses it, or a trigger of another table.
		if err := db.Exec("PRAGMA legacy_alter_table = ON").Error; err != nil {
			return nil, err
		}
		defer func() { db.Exec("PRAGMA legacy_alter_table = OFF") }() // or they would not follow a table that gets another name
	}
	before, err := indexesAndTriggers(db)
	if err != nil {
		return nil, err
	}
	ids, err := lastIDs(db)
	if err != nil {
		return nil, err
	}
	for _, model := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.ParseWithSpecialTableName(model, db.Statement.Table); err != nil {
			return nil, err
		}
		if postgres {
			if err := checkNames(stmt.Schema); err != nil {
				return nil, err
			}
		}
		for _, f := range stmt.Schema.Fields {
			f.DataType = columnType(f, postgres)
		}
		indexRefs(stmt.Schema)
		if changed[stmt.Schema.Table], err = days(db, model, stmt.Schema); err != nil {
			if reason := unreadableName(db, stmt.Schema); reason != "" {
				err = fmt.Errorf("%w: %s", err, reason)
			}
			return nil, err
		}
		if postgres {
			if err := textToJSON(db, stmt.Schema); err != nil {
				return nil, err
			}
			if err := checkCasts(db, stmt.Schema); err != nil { // also of the text that was JSON until now
				return nil, err
			}
		} else if texts, err := checkValues(db, stmt.Schema); err != nil {
			return nil, err
		} else {
			wereJSON = append(wereJSON, texts...)
		}
		schemas = append(schemas, stmt.Schema)
	}
	// In a transaction of its own, or PostgreSQL would answer nothing more after a refusal.
	if err := db.Transaction(func(tx *gorm.DB) error { return withoutComments(tx).AutoMigrate(models...) }); err != nil {
		for _, s := range schemas {
			if reason := cmp.Or(brokenRule(db, s), unreadableName(db, s)); reason != "" {
				return nil, fmt.Errorf("%w: %s", err, reason)
			}
		}
		return nil, whatToDo(err, schemas[0].Table)
	}
	for _, makeText := range wereJSON {
		if err := makeText(); err != nil {
			return nil, err
		}
	}
	for _, s := range schemas {
		if err := cmp.Or(makeLists(db, s), checkSerialized(db, s), checkOnes(db, s)); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(bringBack(db, before), keepLastIDs(db, ids)); err != nil || !postgres || db.Statement.Table != "" {
		return changed, err
	}
	for _, s := range schemas {
		if err := raiseSequence(db, s); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// indexRefs gives every reference an index, or the database would read all stories to find those of an author.
func indexRefs(s *schema.Schema) {
	first := map[*schema.Field]bool{}
	for _, index := range s.ParseIndexes() {
		first[index.Fields[0].Field] = true
	}
	for _, f := range s.Fields {
		if f.DBName == "" || f.IgnoreMigration || first[f] || !formfield.IsRef(formfield.Base(f.FieldType)) {
			continue
		}
		options := strings.TrimPrefix(f.Tag.Get("gorm")+";index", ";") // GORM looks at both for that, and in a tag the first one counts
		f.Tag, f.TagSettings["INDEX"] = reflect.StructTag("gorm:"+strconv.Quote(options)+" "+string(f.Tag)), "INDEX"
	}
}

const longest = 63 // bytes of a name in PostgreSQL

// checkNames refuses what PostgreSQL would cut without a word: the next start would not find the column, and add it again.
func checkNames(s *schema.Schema) error {
	tooLong := func(name string) error {
		return fmt.Errorf("the name %q is too long for PostgreSQL, which keeps %d bytes of it", name, longest)
	}
	if name := s.Table[strings.LastIndex(s.Table, ".")+1:]; len(name) > longest {
		return tooLong(name)
	}
	for _, f := range s.Fields {
		if !f.IgnoreMigration && len(f.DBName) > longest {
			return fmt.Errorf("%w: give the field %s a shorter one with gorm:\"column:...\"", tooLong(f.DBName), f.Name)
		}
	}
	return nil
}

var plainName = regexp.MustCompile(`^\w+$`)

// unreadableName finds what the driver of SQLite cannot read when it replaces a table by a changed copy.
func unreadableName(db *gorm.DB, s *schema.Schema) string {
	if db.Dialector.Name() != "sqlite" {
		return ""
	}
	if !plainName.MatchString(s.Table) {
		return fmt.Sprintf("SQLite cannot change the table %q, because its name has more than plain letters: rename it with SQL first", s.Table)
	}
	for _, f := range s.Fields {
		if f.DBName != "" && !f.IgnoreMigration && !plainName.MatchString(f.DBName) {
			return fmt.Sprintf(`SQLite cannot change the table %q, because the name of the column %q has more than plain letters: `+
				`give the field %s another one with gorm:"column:..." gotail:"was=%s"`, s.Table, f.DBName, f.Name, f.DBName)
		}
	}
	return ""
}

// What helps when a field got another type and its column has values that do not fit.
const (
	newColumn = `give the field a new column with gorm:"column:..."`
	wayOut    = newColumn + ", or change the old values with SQL first"
)

// whatToDo adds a way out to PostgreSQL's refusal to give a column of the table another type.
func whatToDo(err error, table string) error {
	var refused interface{ SQLState() string }
	if !errors.As(err, &refused) {
		return err
	}
	switch code := refused.SQLState(); {
	case strings.HasPrefix(code, "22"):
		return fmt.Errorf("%w: a column of %q has another type now, and this value does not fit: %s", err, table, wayOut)
	case code == "42846", code == "42804": // such as a number that becomes a list
		return fmt.Errorf("%w: a column of %q has another type now, and nothing in it can fit: %s", err, table, newColumn)
	}
	return err
}

// defaultFor is what to do about a new field that may not be empty.
func defaultFor(t reflect.Type) string {
	value := "''"
	switch kind := t.Kind(); {
	case t == reflect.TypeFor[time.Time](): // SQLite takes no moment for a new column, and nothing could read an empty text
		return `make it a *time.Time without "not null"`
	case kind == reflect.Bool:
		value = "false"
	case kind >= reflect.Int && kind <= reflect.Float64:
		value = "0"
	}
	return `give it a default, such as gorm:"not null;default:` + value + `"`
}

// brokenRule finds the rows that a table with new rules does not allow: some with a value twice, or without one.
func brokenRule(db *gorm.DB, s *schema.Schema) string {
	db = db.Session(&gorm.Session{Logger: logger.Discard})
	from := " FROM " + db.Statement.Quote(s.Table)
	var unique [][]string
	for _, f := range s.Fields {
		if f.Unique {
			unique = append(unique, []string{f.DBName})
		}
		if f.DBName == "" || !f.NotNull || f.HasDefaultValue || f.PrimaryKey || db.Migrator().HasColumn(s.Table, f.DBName) {
			continue
		}
		var rows []int
		if db.Raw("SELECT 1" + from + " LIMIT 1").Scan(&rows); len(rows) > 0 {
			return fmt.Sprintf("the column %q of %q is new and may not be empty, but there are rows without it: %s", f.DBName, s.Table, defaultFor(f.IndirectFieldType))
		}
	}
	for _, index := range s.ParseIndexes() {
		if index.Class == "UNIQUE" && index.Where == "" {
			var columns []string
			for _, f := range index.Fields {
				columns = append(columns, f.DBName)
			}
			unique = append(unique, columns)
		}
	}
	for _, columns := range unique {
		quoted := make([]string, len(columns))
		for i, column := range columns {
			quoted[i] = db.Statement.Quote(column)
		}
		var twice []map[string]any
		db.Raw("SELECT " + strings.Join(quoted, ", ") + from + " WHERE " + strings.Join(quoted, " IS NOT NULL AND ") + " IS NOT NULL" +
			" GROUP BY " + strings.Join(quoted, ", ") + " HAVING COUNT(*) > 1 LIMIT 1").Find(&twice)
		if len(twice) == 0 {
			continue
		}
		values := make([]string, len(columns))
		for i, column := range columns {
			values[i] = fmt.Sprintf("%.60q", fmt.Sprint(twice[0][column]))
		}
		return fmt.Sprintf("%q has %s more than once in %s, and that has to be unique now: change those rows first, with SQL or with the program from before",
			s.Table, strings.Join(values, ", "), strings.Join(columns, ", "))
	}
	return ""
}

// checkValues refuses a new type for a column of an SQLite database when a value in it does not
// fit. SQLite would keep the value, and nothing could read its row any more. What it returns has to be done once the
// columns have their new types: before, SQLite would make a number of the text 007 again.
func checkValues(db *gorm.DB, s *schema.Schema) (after []func() error, err error) {
	var columns []struct{ Name, Type string }
	if err := db.Raw("SELECT name, type FROM pragma_table_info(?)", s.Table).Scan(&columns).Error; err != nil {
		return nil, err
	}
	for _, column := range columns {
		f := s.FieldsByDBName[column.Name]
		if f == nil || f.PrimaryKey || f.IgnoreMigration || f.Serializer != nil {
			continue
		}
		if formfield.NeedsColumn(f.IndirectFieldType) { // see makeLists
			continue
		}
		if f.IndirectFieldType.Kind() == reflect.String { // it can hold anything
			if strings.HasPrefix(strings.ToLower(column.Type), "json") && !isJSON(f) {
				after = append(after, func() error { return fromJSON(db, s.Table, f) })
			}
			continue
		}
		kind := db.Dialector.DataTypeOf(f)
		if strings.HasPrefix(strings.ToLower(kind), strings.ToLower(column.Type)) {
			continue // GORM leaves it alone, too: what follows the type is a rule, such as a check
		}
		if err := checkColumn(db, s.Table, f, kind); err != nil {
			return nil, err
		}
	}
	return after, nil
}

// fromJSON makes texts of the strings in a column again, for an older version of the program. A list of blocks stays JSON
// there, and is one when it comes back.
func fromJSON(db *gorm.DB, table string, f *schema.Field) error {
	column := db.Statement.Quote(f.DBName)
	return db.Exec("UPDATE " + db.Statement.Quote(table) + " SET " + column + " = json_extract(" + column + ", '$') WHERE json_valid(" + column + ") AND json_type(" + column + ") = 'text'").Error
}

// checkColumn reads the values from a copy that has the new type.
func checkColumn(db *gorm.DB, table string, f *schema.Field, kind string) error {
	column, from := db.Statement.Quote(f.DBName), db.Statement.Quote(table)
	if isJSON(f) { // which would make a number of the text 007, and take a text in quotes for one without
		if err := db.Exec("UPDATE " + from + " SET " + column + " = json_quote(" + column + ") WHERE typeof(" + column + ") = 'text' AND " + column + " <> '' " +
			"AND CASE WHEN json_valid(" + column + ") THEN json_type(" + column + ") NOT IN ('object', 'array') ELSE 1 END").Error; err != nil {
			return err
		}
	}
	defer db.Exec("DROP TABLE IF EXISTS gotail_values")
	if db.Exec("CREATE TABLE gotail_values ("+column+" "+kind+")").Error != nil ||
		db.Exec("INSERT INTO gotail_values SELECT "+column+" FROM "+from).Error != nil {
		return nil // a rule of the column is about more than its type, and GORM's own copy tells whether it holds
	}
	return checkReadable(db, "gotail_values", table, f, kind)
}

// checkReadable reads the values of f in from as GORM does when it reads a row. table is where they belong.
func checkReadable(db *gorm.DB, from, table string, f *schema.Field, kind string) error {
	column := db.Statement.Quote(f.DBName)
	rows, err := db.Raw("SELECT DISTINCT " + column + " FROM " + db.Statement.Quote(from) + " WHERE " + column + " IS NOT NULL").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if rows.Scan(reflect.New(f.IndirectFieldType).Interface()) != nil {
			var value string
			err := rows.Scan(&value)
			value = strings.Trim(value, `"`) // of JSON
			return errors.Join(err, doesNotFit(table, f, kind, value))
		}
	}
	return rows.Err()
}

// makeLists is for a field that has become a list. What it had before is the first value then: ["News"] for News, and ["7"] for 7.
func makeLists(db *gorm.DB, s *schema.Schema) error {
	for _, f := range s.Fields {
		_, inJSON := f.Serializer.(schema.JSONSerializer)
		if !formfield.NeedsColumn(f.FieldType) || f.Serializer != nil && !inJSON || f.DBName == "" || f.IgnoreMigration {
			continue
		}
		table, column := db.Statement.Quote(s.Table), db.Statement.Quote(f.DBName)
		text := "CAST(" + column + " AS text)"
		var values []string
		if err := db.Raw("SELECT DISTINCT " + text + " FROM " + table + " WHERE " + text + " NOT LIKE '[%' AND " + text + " NOT IN ('', 'null')").Scan(&values).Error; err != nil {
			return err
		}
		for _, value := range values {
			if inJSON && json.Unmarshal([]byte(value), reflect.New(f.FieldType).Interface()) == nil {
				continue // JSON has one text for small numbers
			}
			one, list := value, reflect.New(f.FieldType).Elem()
			if isJSON(f) {
				_ = json.Unmarshal([]byte(value), &one)
			}
			if formfield.SetStored(list, one) != nil {
				return doesNotFit(s.Table, f, f.FieldType.String(), value)
			}
			now := formfield.ListText(list)
			if inJSON {
				raw, _ := json.Marshal(list.Interface())
				now = string(raw)
			}
			if err := db.Exec("UPDATE "+table+" SET "+column+" = ? WHERE "+text+" = ?", now, value).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// checkSerialized refuses a list or a struct that is stored as JSON when nothing in its column can be read as one. For the database it is
// a text, as the field may have been before, and every page with a value would be an error. As long as one fits, the type is right.
func checkSerialized(db *gorm.DB, s *schema.Schema) error {
	for _, f := range s.Fields {
		_, isJSON := f.Serializer.(schema.JSONSerializer)
		isList := f.Serializer == nil && formfield.NeedsColumn(f.FieldType)
		if !isJSON && !isList || f.DBName == "" || f.IgnoreMigration {
			continue
		}
		isRead := func(value string) bool {
			if isList {
				return formfield.SetList(reflect.New(f.FieldType).Elem(), value) == nil
			}
			return json.Unmarshal([]byte(value), reflect.New(f.FieldType).Interface()) == nil
		}
		var values []string
		column, nothing := "CAST("+db.Statement.Quote(f.DBName)+" AS text)", "'', 'null'"
		if f.FieldType.Kind() == reflect.Slice {
			nothing += ", '[]'" // which any list can be
		}
		if err := db.Raw("SELECT " + column + " FROM " + db.Statement.Quote(s.Table) + " WHERE " + column + " NOT IN (" + nothing + ") LIMIT 20").Scan(&values).Error; err != nil {
			return err
		}
		if len(values) > 0 && !slices.ContainsFunc(values, isRead) {
			return doesNotFit(s.Table, f, f.FieldType.String(), values[0])
		}
	}
	return nil
}

// checkOnes refuses a single choice when its column has lists. For a number the database does so itself, but a text can be ["News"] as well,
// and that is what visitors would read.
func checkOnes(db *gorm.DB, s *schema.Schema) error {
	for _, f := range s.Fields {
		t := f.IndirectFieldType
		if t.Kind() != reflect.String || !formfield.HasChoices(t) || f.DBName == "" || f.IgnoreMigration {
			continue
		}
		var values []string
		column := "CAST(" + db.Statement.Quote(f.DBName) + " AS text)"
		if err := db.Raw("SELECT DISTINCT " + column + " FROM " + db.Statement.Quote(s.Table) + " WHERE " + column + " LIKE '[%]'").Scan(&values).Error; err != nil {
			return err
		}
		slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) }) // [] would say little
		if i := slices.IndexFunc(values, formfield.IsListText); i >= 0 {
			return doesNotFit(s.Table, f, t.String(), values[i])
		}
	}
	return nil
}

func doesNotFit(table string, f *schema.Field, kind, value string) error {
	return fmt.Errorf("the column %q of %q is %s now, and %.60q does not fit: %s", f.DBName, table, kind, value, wayOut)
}

var (
	aText   = regexp.MustCompile(`^(text|varchar|bpchar)`)
	aNumber = regexp.MustCompile(`^(smallint|integer|bigint|numeric|real|double precision)`)
	narrow  = regexp.MustCompile(`^((varchar|bpchar|numeric)\(.+\)|smallint|integer|bigint|boolean)$`)
)

// checkCasts refuses a type that would cut a text or round a number. PostgreSQL does so without a word in the cast with which
// GORM changes a column.
func checkCasts(db *gorm.DB, s *schema.Schema) error {
	var columns []struct{ Name, Type string }
	if err := db.Raw("SELECT attname AS name, replace(replace(format_type(atttypid, atttypmod), 'character varying', 'varchar'), 'character(', 'bpchar(') AS type "+
		"FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped", db.Statement.Quote(s.Table)).Scan(&columns).Error; err != nil {
		return err
	}
	for _, c := range columns {
		f := s.FieldsByDBName[c.Name]
		if f == nil || f.PrimaryKey || f.IgnoreMigration {
			continue
		}
		kind, column := strings.ToLower(db.Dialector.DataTypeOf(f)), db.Statement.Quote(c.Name)
		if kind == c.Type || !narrow.MatchString(kind) || !aNumber.MatchString(c.Type) && !aText.MatchString(kind) {
			continue
		}
		was, there := column, "::"+kind+"::"+c.Type
		switch {
		case aText.MatchString(kind): // a date or a number can be cut as well
			was, there = column+"::text", "::"+kind+"::text"
		case kind == "boolean":
			there = "::int::boolean::int::" + c.Type
		}
		var lost []string
		if err := db.Raw("SELECT " + column + "::text FROM " + db.Statement.Quote(s.Table) + " WHERE " + was + there + " <> " + was + " LIMIT 1").Scan(&lost).Error; err != nil {
			return whatToDo(err, s.Table)
		}
		if len(lost) > 0 {
			return doesNotFit(s.Table, f, kind, lost[0])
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

// textToJSON keeps what is in a text column that is JSON now, which PostgreSQL would refuse, and makes a text
// of it again for an older version of the program. A list of blocks stays JSON there, and is one when it comes back.
func textToJSON(db *gorm.DB, s *schema.Schema) error {
	var columns []struct{ Name, Type string }
	err := db.Raw("SELECT column_name AS name, data_type AS type FROM information_schema.columns WHERE table_schema = current_schema() "+
		"AND table_name = ? AND data_type IN ('text', 'character varying', 'jsonb')", s.Table).Scan(&columns).Error
	for _, column := range columns {
		if err != nil {
			return err
		}
		f, wasJSON := s.FieldsByDBName[column.Name], column.Type == "jsonb"
		if f == nil || f.IgnoreMigration || wasJSON == isJSON(f) {
			continue
		}
		empty := `""` // of a list of blocks. Nothing else can be read from it.
		if f.Serializer != nil {
			empty = "null"
		}
		change := strings.NewReplacer("$table", db.Statement.Quote(s.Table), "$column", db.Statement.Quote(f.DBName), "$empty", "'"+empty+"'")
		if wasJSON {
			if f.IndirectFieldType.Kind() == reflect.String {
				err = db.Exec(change.Replace("ALTER TABLE $table ALTER COLUMN $column TYPE text USING $column #>> '{}'")).Error
			}
			continue
		}
		err = db.Exec(change.Replace(`DO $$
			DECLARE old record;
			BEGIN
				ALTER TABLE $table ALTER COLUMN $column TYPE text;
				FOR old IN SELECT ctid AS place, $column AS value FROM $table WHERE $column IS NOT NULL LOOP
					BEGIN
						CONTINUE WHEN jsonb_typeof(old.value::jsonb) IN ('object', 'array');
					EXCEPTION WHEN data_exception THEN -- a plain text
					END;
					UPDATE $table SET $column = CASE old.value WHEN '' THEN $empty ELSE to_jsonb(old.value)::text END WHERE ctid = old.place;
				END LOOP;
				ALTER TABLE $table ALTER COLUMN $column TYPE jsonb USING $column::jsonb;
			END $$`)).Error
		if err == nil && f.Serializer == nil && !formfield.NeedsColumn(f.IndirectFieldType) { // see makeLists
			err = checkReadable(db, s.Table, s.Table, f, "jsonb")
		}
	}
	return err
}

func isJSON(f *schema.Field) bool {
	return strings.HasPrefix(strings.ToLower(string(f.DataType)), "json")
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
	switch mode := formfield.DateMode(f.Tag); {
	case kind == schema.Time && mode == "date":
		return "date"
	case kind == schema.Time && mode == "time" && postgres:
		return aTimeOfDay
	case kind == schema.Time && mode == "time":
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
