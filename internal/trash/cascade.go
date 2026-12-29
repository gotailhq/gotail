package trash

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/stored"
)

// These find the columns that refer to a table. With ON DELETE CASCADE their rows go with its rows. With SET NULL and SET DEFAULT they
// stay, and empty is the SQL of what the database puts into the column.
const (
	keysPostgres = `SELECT child.relname AS "table", mine.attname AS "column", theirs.attname AS "to",
			CASE key.confdeltype WHEN 'c' THEN '' WHEN 'n' THEN 'NULL' ELSE coalesce(pg_get_expr(def.adbin, def.adrelid), 'NULL') END AS empty
		FROM pg_constraint key
		JOIN pg_class child ON child.oid = key.conrelid
		JOIN pg_attribute mine ON mine.attrelid = key.conrelid AND mine.attnum = key.conkey[1]
		JOIN pg_attribute theirs ON theirs.attrelid = key.confrelid AND theirs.attnum = key.confkey[1]
		LEFT JOIN pg_attrdef def ON def.adrelid = key.conrelid AND def.adnum = key.conkey[1]
		WHERE key.confrelid = to_regclass(?) AND key.confdeltype IN ('c', 'n', 'd') AND cardinality(key.conkey) = 1 AND key.conparentid = 0
		ORDER BY 1, 2`
	// Unless a project switches foreign keys on, SQLite leaves such rows alone. A key that names no column means the primary key.
	keysSQLite = `SELECT child.name AS "table", key."from" AS "column", coalesce(key."to", (SELECT name FROM pragma_table_info(key."table") WHERE pk = key.seq + 1)) AS "to",
			CASE key.on_delete WHEN 'CASCADE' THEN '' WHEN 'SET NULL' THEN 'NULL'
				ELSE coalesce((SELECT dflt_value FROM pragma_table_info(child.name) WHERE name = key."from"), 'NULL') END AS empty
		FROM sqlite_master child, pragma_foreign_key_list(child.name) key, pragma_foreign_keys here
		WHERE here.foreign_keys AND child.type = 'table' AND key."table" = ? COLLATE NOCASE AND key.on_delete IN ('CASCADE', 'SET NULL', 'SET DEFAULT')
		ORDER BY 1, 2`
)

// These find what the columns of a table refer to. empty is the SQL of what the database puts into the column when that is deleted, if
// it does so.
const (
	refersPostgres = `SELECT mine.attname AS "column", key.confrelid::regclass::text AS "table", theirs.attname AS "to",
			CASE key.confdeltype WHEN 'n' THEN 'NULL' WHEN 'd' THEN coalesce(pg_get_expr(def.adbin, def.adrelid), 'NULL') ELSE '' END AS empty
		FROM pg_constraint key
		JOIN pg_attribute mine ON mine.attrelid = key.conrelid AND mine.attnum = key.conkey[1]
		JOIN pg_attribute theirs ON theirs.attrelid = key.confrelid AND theirs.attnum = key.confkey[1]
		LEFT JOIN pg_attrdef def ON def.adrelid = key.conrelid AND def.adnum = key.conkey[1]
		WHERE key.conrelid = to_regclass(?) AND key.contype = 'f' AND cardinality(key.conkey) = 1`
	refersSQLite = `SELECT key."from" AS "column", key."table" AS "table", coalesce(key."to", (SELECT name FROM pragma_table_info(key."table") WHERE pk = key.seq + 1)) AS "to",
			CASE key.on_delete WHEN 'SET NULL' THEN 'NULL' WHEN 'SET DEFAULT' THEN coalesce((SELECT dflt_value FROM pragma_table_info(?1) WHERE name = key."from"), 'NULL') ELSE '' END AS empty
		FROM pragma_foreign_key_list(?1) key, pragma_foreign_keys here WHERE here.foreign_keys`
)

// reference is a column that refers to another table.
type reference struct {
	Column, Table, To, Empty string

	gone, later map[string]bool // the values whose rows are not there: for good, or only not yet
}

// lacks looks for what the rows refer to and what is not there. Rows among toCome have their turn later.
func (t Table) lacks(tx *gorm.DB, toCome []Own) (all []reference, err error) {
	err = tx.Transaction(func(tx *gorm.DB) error { // PostgreSQL goes on only after a savepoint
		tx = tx.Session(&gorm.Session{NewDB: true})
		query, name := refersSQLite, t.Name
		if isPostgres(tx) {
			query, name = refersPostgres, tx.Statement.Quote(t.Name)
		}
		if err := tx.Raw(query, name).Scan(&all).Error; err != nil {
			return fmt.Errorf("trash: looking for what %s refers to: %w", t.Name, err)
		}
		for k := range all {
			key := &all[k]
			key.gone, key.later = map[string]bool{}, map[string]bool{}
			for i := range t.Rows {
				if v := t.get(i, key.Column).Any(); v != nil {
					key.gone[fmt.Sprint(v)] = true
				}
			}
			for _, other := range toCome {
				if strings.EqualFold(other.Name, strings.ReplaceAll(key.Table, `"`, "")) {
					for i := range other.Rows {
						if id := fmt.Sprint(other.get(i, key.To).Any()); key.gone[id] {
							key.later[id] = true
							delete(key.gone, id)
						}
					}
				}
			}
			table, to := key.Table, "CAST("+tx.Statement.Quote(key.To)+" AS text)"
			if !isPostgres(tx) {
				table = tx.Statement.Quote(table)
			}
			for some := range slices.Chunk(slices.Collect(maps.Keys(key.gone)), 500) {
				var found []string
				if err := tx.Raw("SELECT "+to+" FROM "+table+" WHERE "+to+" IN ?", some).Scan(&found).Error; err != nil {
					return err
				}
				for _, id := range found {
					delete(key.gone, id)
				}
			}
		}
		return nil
	})
	return all, err
}

// without does with the rows what the database would have done if they had been there when what they refer to was deleted for good.
func (t Table) without(tx *gorm.DB, all []reference) {
	for _, key := range all {
		var empty stored.Value
		if len(key.gone) == 0 || key.Empty == "" || tx.Raw("SELECT CAST("+key.Empty+" AS text)").Row().Scan(&empty.Text) != nil {
			continue
		}
		at := slices.Index(t.Columns, key.Column)
		for i := range t.Rows {
			if v := t.get(i, key.Column).Any(); v != nil && key.gone[fmt.Sprint(v)] {
				t.Rows[i][at] = empty
			}
		}
	}
}

// waiting empties what refers to rows that have their turn later, where a column can be empty. What it returns fills it in again.
func (t Table) waiting(tx *gorm.DB, all []reference) (again []Referrers) {
	columns, err := columnsOf(tx, t.Name)
	if err != nil {
		return nil // the next try fails as well
	}
	var keys []string
	for _, c := range columns {
		if c.IsKey {
			keys = append(keys, c.Name)
		}
	}
	for _, key := range all {
		if !slices.ContainsFunc(columns, func(c column) bool { return c.Name == key.Column && !c.IsKey && !c.IsRequired }) {
			continue
		}
		at, rest := slices.Index(t.Columns, key.Column), Table{Name: t.Name, Columns: append(slices.Clone(keys), key.Column)}
		for i := range t.Rows {
			if v := t.get(i, key.Column).Any(); v != nil && key.later[fmt.Sprint(v)] {
				var row []stored.Value
				for _, name := range rest.Columns {
					row = append(row, t.get(i, name))
				}
				rest.Rows, t.Rows[i][at] = append(rest.Rows, row), stored.Value{}
			}
		}
		if len(rest.Rows) > 0 {
			again = append(again, Referrers{rest, "NULL"})
		}
	}
	return again
}

// inTrash returns the title of an entry with something that is gone, but only into the trash bin: by itself, with its section, or along
// with what it belongs to.
func inTrash(tx *gorm.DB, all []reference) (title string, err error) {
	for _, key := range all {
		if len(key.gone) == 0 {
			continue
		}
		table := strings.ReplaceAll(key.Table, `"`, "")
		name, err := json.Marshal(table)
		if err != nil {
			return "", err
		}
		var ids []uint
		like := `%{"Name":` + string(name) + `,%`
		if err := tx.Model(&Entry{}).Where("kind <> ? AND (data LIKE ? OR belongings LIKE ?)", File, like, like).Order("id DESC").Pluck("id", &ids).Error; err != nil {
			return "", err
		}
		for _, id := range ids {
			e, err := Find(tx, id)
			if err == nil && !e.has(table, key) {
				continue
			}
			if err == nil && e.Kind == Rest {
				e, err = Find(tx, e.ObjectID)
			}
			return cmp.Or(e.Title, "(untitled)"), err // as the list of the trash bin calls it
		}
	}
	return "", nil
}

func (e *Entry) has(table string, key reference) bool {
	for _, t := range slices.Concat(e.Data, e.Belongings) {
		for i := range t.Rows {
			if strings.EqualFold(t.Name, table) && key.gone[fmt.Sprint(t.get(i, key.To).Any())] {
				return true
			}
		}
	}
	return false
}

// Referrers are rows that stay when what they refer to is deleted, with nothing but their primary key and the column that the database
// empties.
type Referrers struct {
	Table
	Empty string
}

// cascade reads the rows that the database deletes along with those of t, and with those in turn, and what refers to any of them.
// seen are the rows that were read already.
func (e *Entry) cascade(db *gorm.DB, t Table, seen map[identity]bool) error {
	db = db.Session(&gorm.Session{NewDB: true})
	query, name := keysSQLite, t.Name
	if isPostgres(db) {
		query, name = keysPostgres, db.Statement.Quote(t.Name)
	}
	var keys []struct{ Table, Column, To, Empty string }
	if err := db.Raw(query, name).Scan(&keys).Error; err != nil {
		return fmt.Errorf("trash: looking for what belongs to %s: %w", t.Name, err)
	}
	for _, row := range t.Rows {
		seen[identityOf(t.Name, row)] = true
	}
	for _, key := range keys {
		ids := make([]any, len(t.Rows))
		for i := range t.Rows {
			ids[i] = t.get(i, key.To).Any()
		}
		for some := range slices.Chunk(ids, 500) {
			rows, err := read(db.Table(key.Table).Where(clause.IN{Column: key.Column, Values: some}), func(c column) bool {
				return key.Empty == "" || c.IsKey || c.Name == key.Column
			})
			if err != nil {
				return err
			}
			if key.Empty != "" {
				if len(rows.Rows) > 0 {
					e.Referrers = append(e.Referrers, Referrers{rows, key.Empty})
				}
				continue
			}
			rows.Rows = slices.DeleteFunc(rows.Rows, func(row []stored.Value) bool { return seen[identityOf(rows.Name, row)] })
			if len(rows.Rows) == 0 {
				continue
			}
			e.Belongings = append(e.Belongings, rows)
			if err := e.cascade(db, rows, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// identity is short: there may be a hundred thousand rows.
type identity [sha256.Size]byte

func identityOf(table string, row []stored.Value) identity {
	values := make([]any, len(row))
	for i, v := range row {
		values[i] = v.Any()
	}
	return sha256.Sum256(fmt.Appendf(nil, "%s %#v", table, values))
}
