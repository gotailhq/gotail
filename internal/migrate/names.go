package migrate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
	"gotail.org/internal/logs"
)

// Changes are the fields of a table that have a new name now, in the order in which they got it, and those that have become a day
// or were one.
type Changes struct {
	Table  string
	Fields []Rename
	Days   []Day
}

// Rename is a new name for a field.
type Rename struct {
	Was, Is string // its column
	Before  string // what it is called in old versions, as a column would be
	Form    string // what it is called there now
}

// Model is Tables for a model of the project and those that it refers to. The columns of fields with gotail:"was=summary" get
// their new names first. changed does the same wherever else they are stored.
func Model(db *gorm.DB, model any, changed func(tx *gorm.DB, c Changes) error) error {
	return AllOrNothing(db, func(tx *gorm.DB) error {
		plain := tx.Session(&gorm.Session{NewDB: true})
		models := []any{model}
		if gorm, ok := tx.Migrator().(interface{ ReorderModels([]any, bool) []any }); ok && tx.Statement.Table == "" {
			models = gorm.ReorderModels(models, true)
		}
		var all []Changes
		for _, m := range models {
			stmt := &gorm.Statement{DB: tx}
			if err := stmt.ParseWithSpecialTableName(m, tx.Statement.Table); err != nil {
				return err
			}
			n := names{db: plain, schema: stmt.Schema}
			if err := n.change(); err != nil {
				return fmt.Errorf("new names in %q: %w", stmt.Schema.Table, err)
			}
			all = append(all, Changes{Table: stmt.Schema.Table, Fields: n.renamed})
		}
		days, err := tables(tx, []any{model})
		for _, c := range all {
			if c.Days = days[c.Table]; err == nil && len(c.Fields)+len(c.Days) > 0 {
				err = changed(plain, c)
			}
		}
		return err
	})
}

type names struct {
	db      *gorm.DB
	schema  *schema.Schema
	columns []string // in the database
	renamed []Rename
}

// change gives a field the column with its old name when it has none yet, or one that nobody has filled in.
func (n *names) change() error {
	var fields []*schema.Field
	for _, f := range n.schema.Fields {
		if f.DBName != "" && !f.IgnoreMigration && formfield.Was(f.Tag) != "" {
			fields = append(fields, f)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	query, table := "SELECT name FROM pragma_table_info(?)", n.schema.Table
	if n.isPostgres() {
		query, table = "SELECT attname FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped", n.quote(table)
	}
	if err := n.db.Raw(query, table).Scan(&n.columns).Error; err != nil {
		return err
	}
	for range fields { // when a becomes b, and b becomes c, that goes first
		for _, f := range fields {
			was := n.before(f)
			if was == "" || slices.Contains(n.columns, f.DBName) {
				continue
			}
			if err := n.rename(was, f.DBName); err != nil {
				return err
			}
			n.note(f, was)
		}
	}
	for _, f := range fields { // the program has run without the old name in the tag
		was := n.before(f)
		if len(n.columns) > 0 && !slices.Contains(n.columns, f.DBName) {
			logs.Default().Warn("gotail: a new field begins empty, because there is no column with its old name",
				"table", n.schema.Table, "was", formfield.Was(f.Tag), "is", f.DBName)
		}
		if was == "" || n.isField(was) || n.isNew(f.DBName) {
			continue
		}
		isUsed, err := n.isUsed(f.DBName, f.DefaultValueInterface)
		if err != nil {
			return err
		}
		if isUsed {
			if isUsed, err = n.isUsed(was, nil); err != nil {
				return err
			}
			if isUsed { // only the project can know which of them belongs to the field
				logs.Default().Warn("gotail: a field does not get the content of its old name, because it has some already",
					"table", n.schema.Table, "was", was, "is", f.DBName)
			}
			continue
		}
		aside := f.DBName + "_before" // with a rule, SQLite could not drop it
		if len(aside) > longest || slices.Contains(n.columns, aside) {
			aside = was // two releases run in turn, and must not leave a column each time
		}
		for _, step := range [][2]string{{was, "gotail_renames"}, {f.DBName, aside}, {"gotail_renames", f.DBName}} {
			if err := n.rename(step[0], step[1]); err != nil {
				return err
			}
		}
		n.note(f, was)
	}
	return nil
}

func (n *names) isPostgres() bool         { return n.db.Dialector.Name() == "postgres" }
func (n *names) quote(name string) string { return n.db.Statement.Quote(name) }
func (n *names) isField(column string) bool {
	f := n.schema.FieldsByDBName[column]
	return f != nil && !f.IgnoreMigration
}

// isNew reports whether the column has got its name just now. No other field had it before.
func (n *names) isNew(column string) bool {
	return slices.ContainsFunc(n.renamed, func(r Rename) bool { return r.Is == column })
}

// before returns the column with the old name of f. It is empty if there is none.
func (n *names) before(f *schema.Field) string {
	place := func(f *schema.Field) string { return strings.Join(f.BindNames[:len(f.BindNames)-1], ".") }
	was := formfield.Was(f.Tag) // the project may have chosen the name of the column itself
	name := n.db.NamingStrategy.ColumnName("", was)
	for _, column := range []string{n.prefix(f) + was, was, n.prefix(f) + name, name} {
		isElsewhere := n.isField(column) && place(n.schema.FieldsByDBName[column]) != place(f)
		if slices.Contains(n.columns, column) && column != f.DBName && !n.isNew(column) && !isElsewhere {
			return column
		}
	}
	return ""
}

// prefix is that of the embedded struct that f is in.
func (n *names) prefix(f *schema.Field) string {
	return strings.TrimSuffix(f.DBName, cmp.Or(f.TagSettings["COLUMN"], n.db.NamingStrategy.ColumnName("", f.Name)))
}

func (n *names) note(f *schema.Field, was string) {
	n.renamed = append(n.renamed, Rename{was, f.DBName, strings.TrimPrefix(was, n.prefix(f)), formfield.Name(f.StructField)})
	logs.Default().Info("gotail: a field gets its new name", "table", n.schema.Table, "was", was, "is", f.DBName)
}

// isUsed reports whether any row has more in the column than what stands there when nobody has filled it in.
func (n *names) isUsed(column string, byDefault any) (isUsed bool, err error) {
	text := "CAST(" + n.quote(column) + " AS text)"
	query := "SELECT 1 FROM " + n.quote(n.schema.Table) + " WHERE trim(" + text + `, '0.') NOT IN ('', 'false', 'null', '""', '[]', '{}', '{"items":[]}', '{"items": []}') ` +
		"AND " + text + " NOT LIKE '0001-01-01%' AND " + text + " NOT LIKE '% BC'"
	var args []any
	if byDefault != nil {
		query, args = query+" AND "+n.quote(column)+" <> ?", append(args, byDefault)
	}
	return isUsed, n.db.Raw("SELECT EXISTS ("+query+")", args...).Scan(&isUsed).Error
}

// rename takes along the index that has its name from the column. GORM would look for it under the new name, and find the old
// one when another field gets that.
func (n *names) rename(from, to string) error {
	table, naming := n.schema.Table, n.db.NamingStrategy
	steps := []string{"ALTER TABLE " + n.quote(table) + " RENAME COLUMN " + n.quote(from) + " TO " + n.quote(to)}
	if n.isPostgres() {
		for _, of := range []func(table, column string) string{naming.IndexName, naming.UniqueName} {
			steps = append(steps, "ALTER INDEX IF EXISTS "+n.quote(of(table, from))+" RENAME TO "+n.quote(of(table, to)))
		}
	} else { // GORM makes it again
		steps = append(steps, "DROP INDEX IF EXISTS "+n.quote(naming.IndexName(table, from)))
	}
	for _, sql := range steps {
		if err := n.db.Exec(sql).Error; err != nil {
			return err
		}
	}
	n.columns[slices.Index(n.columns, from)] = to
	return nil
}
