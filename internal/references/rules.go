package references

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// Every table with lists has a rule in the database, made of triggers: when a row is new, changed or gone, its lines follow in the same
// transaction. So it makes no difference who changes the row: this program, another one with the same database, or somebody with SQL.
//
// The name of a rule has a sum of what it does in it. One with the right name is the right one.

const rules = "gotail_references_"

type rule struct {
	names []string // of its triggers
	make  []string
	fill  []string // for what is there already
}

// ruleOf writes the rule for a table.
func ruleOf(db *gorm.DB, l *Lists) (r rule) {
	quote := db.Statement.Quote
	text := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	values := "json_each(CASE WHEN json_valid(%[1]s) THEN CASE WHEN json_type(%[1]s) = 'array' THEN %[1]s ELSE '[]' END ELSE '[]' END)"
	insert, orNot := "INSERT OR IGNORE INTO ", ""
	isPostgres := db.Dialector.Name() == "postgres"
	if isPostgres {
		values, insert, orNot = "gotail_list(%s::text) AS value", "INSERT INTO ", " ON CONFLICT DO NOTHING"
	}
	lines := func(row, from string) (all []string) {
		for _, f := range l.fields {
			of := fmt.Sprintf(values, row+"."+quote(f.DBName))
			all = append(all, fmt.Sprintf("%s%s (owner_table, owner_id, field, value) SELECT %s, %s.%s, %s, value FROM %s%s%s", insert, table, text(l.Owner), row, quote(l.key), text(f.DBName), from, of, orNot))
		}
		return all
	}
	forget := func(row string) string {
		return fmt.Sprintf("DELETE FROM %s WHERE owner_table = %s AND owner_id = %s.%s", table, text(l.Owner), row, quote(l.key))
	}
	var columns, isOther []string
	for _, name := range append([]string{l.key}, l.names()...) {
		columns = append(columns, quote(name))
		if isPostgres {
			isOther = append(isOther, fmt.Sprintf("NEW.%[1]s::text IS DISTINCT FROM OLD.%[1]s::text", quote(name)))
		} else {
			isOther = append(isOther, fmt.Sprintf("NEW.%[1]s IS NOT OLD.%[1]s", quote(name)))
		}
	}
	// A new row may have the ID of one that went away with its whole table.
	isNew, isGone := strings.Join(append([]string{forget("NEW")}, lines("NEW", "")...), "; ")+";", forget("OLD")+";"
	changed := strings.Join(isOther, " OR ")
	r.fill = lines("t", quote(l.Table)+" AS t, ")

	sum := fnv.New64a()
	_, _ = fmt.Fprint(sum, db.Dialector.Name(), l.Table, columns, changed, isNew, isGone)
	name := fmt.Sprintf("%s%x", rules, sum.Sum64())
	if isPostgres {
		r.names = []string{name}
		r.make = []string{
			"CREATE FUNCTION " + name + "() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$ BEGIN " +
				"IF TG_OP = 'UPDATE' THEN IF NOT (" + changed + ") THEN RETURN NULL; END IF; END IF; " +
				"IF TG_OP <> 'INSERT' THEN " + isGone + " END IF; " +
				"IF TG_OP <> 'DELETE' THEN " + isNew + " END IF; RETURN NULL; END $$",
			"CREATE TRIGGER " + name + " AFTER INSERT OR UPDATE OR DELETE ON " + quote(l.Table) + " FOR EACH ROW EXECUTE FUNCTION " + name + "()",
		}
		return r
	}
	for _, step := range [][3]string{
		{"_insert", "INSERT", isNew}, {"_delete", "DELETE", isGone},
		{"_update", "UPDATE OF " + strings.Join(columns, ", "), isGone + " " + isNew},
	} {
		when := ""
		if step[0] == "_update" {
			when = " WHEN " + changed
		}
		r.names = append(r.names, name+step[0])
		r.make = append(r.make, "CREATE TRIGGER "+name+step[0]+" AFTER "+step[1]+" ON "+quote(l.Table)+when+" BEGIN "+step[2]+" END")
	}
	return r
}

func (l *Lists) names() (all []string) {
	for _, f := range l.fields {
		all = append(all, f.DBName)
	}
	return all
}

// listInPostgres has the values of a list of JSON, and nothing for any other text.
const listInPostgres = "CREATE OR REPLACE FUNCTION gotail_list(stored text) RETURNS SETOF text LANGUAGE plpgsql IMMUTABLE STRICT AS $$ BEGIN " +
	"IF ltrim(stored) LIKE '[%' THEN RETURN QUERY SELECT jsonb_array_elements_text(stored::jsonb); END IF; EXCEPTION WHEN data_exception THEN RETURN; END $$"

// namesIn lists the rules that a database has.
func namesIn(db *gorm.DB) (names []string, err error) {
	query := "SELECT name FROM sqlite_master WHERE type = 'trigger' ORDER BY name"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT t.tgname FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND NOT t.tgisinternal"
	}
	return ours(db, query)
}

func ours(db *gorm.DB, query string) (names []string, err error) {
	err = db.Raw(query).Scan(&names).Error
	names = slices.DeleteFunc(names, func(name string) bool { return !strings.HasPrefix(name, rules) })
	slices.Sort(names)
	return names, err
}

// Stop takes the rules away before a migration when the project has other lists than before, because they speak of the old ones. Keep makes
// the new ones. Both belong into the transaction of the migration.
func (b *Book) Stop(db *gorm.DB) error {
	_, isRight, err := b.look(db)
	if err != nil || isRight {
		return err
	}
	return dropAll(db)
}

// Keep makes the rules when one is missing, and the table anew: at the first start, when the project has other lists than before, and after
// somebody has let GORM change a table of SQLite, which makes a copy of it without any trigger.
func (b *Book) Keep(db *gorm.DB) error {
	wanted, isRight, err := b.look(db)
	if err != nil || isRight {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := dropAll(tx); err != nil {
			return err
		}
		var all []string
		if tx.Dialector.Name() == "postgres" {
			all = append(all, listInPostgres)
		}
		for _, r := range wanted {
			all = append(all, r.make...)
		}
		all = append(all, "DELETE FROM "+table)
		for _, r := range wanted {
			all = append(all, r.fill...)
		}
		for _, sql := range all {
			if err := tx.Exec(sql).Error; err != nil {
				return fmt.Errorf("references: %w", err)
			}
		}
		return nil
	})
}

// look compares the rules that there should be with those that are there.
func (b *Book) look(db *gorm.DB) (wanted []rule, isRight bool, err error) {
	var names []string
	if known := b.known.Load(); known != nil {
		for _, l := range *known {
			r := ruleOf(db, l)
			wanted, names = append(wanted, r), append(names, r.names...)
		}
	}
	slices.Sort(names)
	there, err := namesIn(db)
	return wanted, slices.Equal(names, there), err
}

func dropAll(db *gorm.DB) error {
	drop, names, err := "DROP TRIGGER %s", []string(nil), error(nil)
	if db.Dialector.Name() == "postgres" { // where a function takes its trigger along, and stays when somebody drops the table
		drop = "DROP FUNCTION %s() CASCADE"
		names, err = ours(db, "SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = current_schema()")
	} else {
		names, err = namesIn(db)
	}
	for _, name := range names {
		if err == nil {
			err = db.Exec(fmt.Sprintf(drop, name)).Error
		}
	}
	return err
}

// Migrate makes the table. On SQLite it is its own index, which has less to write.
func Migrate(db *gorm.DB, migrate func(db *gorm.DB, models ...any) error) error {
	if db.Dialector.Name() == "sqlite" {
		db = db.Set("gorm:table_options", " WITHOUT ROWID")
	}
	return migrate(db, &Reference{})
}
