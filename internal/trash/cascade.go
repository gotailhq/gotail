package trash

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/logs"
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

// gone is what some rows refer to in a column, and what is not in the database.
type gone struct {
	Column, Table, To, Empty string

	ids map[string]bool `gorm:"-"`
}

// whatIsGone looks for all that the rows refer to. What is in toCome is not gone.
func (t Table) whatIsGone(tx *gorm.DB, toCome ...Table) (all []gone, err error) {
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
			key.ids = map[string]bool{}
			for i := range t.Rows {
				if v := t.get(i, key.Column).Any(); v != nil {
					key.ids[fmt.Sprint(v)] = true
				}
			}
			for _, other := range toCome {
				if strings.EqualFold(other.Name, strings.ReplaceAll(key.Table, `"`, "")) {
					for i := range other.Rows {
						delete(key.ids, fmt.Sprint(other.get(i, key.To).Any()))
					}
				}
			}
			table, to := key.Table, "CAST("+tx.Statement.Quote(key.To)+" AS text)"
			if !isPostgres(tx) {
				table = tx.Statement.Quote(table)
			}
			for some := range slices.Chunk(slices.Collect(maps.Keys(key.ids)), 500) {
				var found []string
				if err := tx.Raw("SELECT "+to+" FROM "+table+" WHERE "+to+" IN ?", some).Scan(&found).Error; err != nil {
					return err
				}
				for _, id := range found {
					delete(key.ids, id)
				}
			}
		}
		return nil
	})
	return slices.DeleteFunc(all, func(key gone) bool { return len(key.ids) == 0 }), err
}

// without does with the rows what the database would have done if they had been there when all was deleted. It reports whether it is
// worth another try.
func (t Table) without(tx *gorm.DB, all []gone) (isChanged bool) {
	for _, key := range all {
		var empty stored.Value
		if key.Empty == "" || tx.Raw("SELECT CAST("+key.Empty+" AS text)").Row().Scan(&empty.Text) != nil {
			continue
		}
		at := slices.Index(t.Columns, key.Column)
		for i := range t.Rows {
			if v := t.get(i, key.Column).Any(); v != nil && key.ids[fmt.Sprint(v)] {
				t.Rows[i][at], isChanged = empty, true
			}
		}
	}
	return isChanged
}

// inTrash returns the title of an entry with something that is gone, but only into the trash bin: by itself, with its section, or along
// with what it belongs to.
func inTrash(tx *gorm.DB, all []gone) (title string, err error) {
	for _, key := range all {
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

func (e *Entry) has(table string, key gone) bool {
	for _, t := range slices.Concat(e.Data, e.Belongings) {
		for i := range t.Rows {
			if strings.EqualFold(t.Name, table) && key.ids[fmt.Sprint(t.get(i, key.To).Any())] {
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

// WriteBelongings puts back the rows that the database had deleted along with e, and lets others refer to e again. One stays away
// when its place is taken, or when something else that it refers to is gone. The log says so.
func (e *Entry) WriteBelongings(tx *gorm.DB) {
	left := slices.DeleteFunc(e.Belongings, func(t Table) bool { return t.Try(tx, nil) == nil }) // nearly always all of them
	empty := func(t Table, toCome ...Table) bool {
		all, err := t.whatIsGone(tx, toCome...)
		return err == nil && t.without(tx, all)
	}
	for _, t := range left {
		empty(t, left...)
	}
	for {
		left = WriteAll(tx, left, func(string) any { return nil })
		// Some may refer to each other in a circle. They go without that.
		var refused []Table
		for _, t := range left {
			if empty(t) {
				t = t.writeParts(tx, nil)
			}
			if len(t.Rows) > 0 {
				refused = append(refused, t)
			}
		}
		if count(refused) == count(left) {
			break
		}
		left = refused
	}
	lost := map[string]int{}
	for _, t := range left {
		lost[t.Name] += len(t.Rows)
	}
	for _, t := range left {
		if n, isNew := lost[t.Name]; isNew {
			logs.Default().Warn("gotail trash: rows of the project could not come back", "of", e.Title, "table", t.Name, "rows", n, "error", t.Try(tx, nil))
			delete(lost, t.Name)
		}
	}
	for _, r := range e.Referrers {
		if err := tx.Transaction(r.write); err != nil {
			logs.Default().Warn("gotail trash: rows of the project could not refer to it again", "of", e.Title, "table", r.Name, "rows", len(r.Rows), "error", err)
		}
	}
}

// write fills the column again where it is still empty.
func (r Referrers) write(tx *gorm.DB) error {
	now, err := columnsOf(tx, r.Name)
	if err != nil {
		return err
	}
	var keys []string
	refers := slices.Clone(r.Columns)
	for _, c := range now {
		if at := slices.Index(refers, c.Name); at >= 0 && c.IsKey {
			keys, refers = append(keys, c.Name), slices.Delete(refers, at, at+1)
		}
	}
	if len(keys) == 0 || len(refers) != 1 {
		return errors.New("the table needs a primary key that does not refer to anything")
	}
	same, values := map[string][][]any{}, map[string]any{} // most rows refer to the same thing
	for i := range r.Rows {
		value := r.get(i, refers[0]).Any()
		id, name := make([]any, len(keys)), fmt.Sprintf("%#v", value)
		for at, key := range keys {
			id[at] = r.get(i, key).Any()
		}
		same[name], values[name] = append(same[name], id), value
	}
	columns := make([]clause.Column, len(keys))
	for i, key := range keys {
		columns[i].Name = key
	}
	for name, ids := range same {
		for some := range slices.Chunk(ids, 500) {
			empty := tx.Table(r.Name).Where("? IN ?", columns, some).Where("? IS NOT DISTINCT FROM ("+r.Empty+")", clause.Column{Name: refers[0]})
			if err := empty.UpdateColumn(refers[0], values[name]).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func count(tables []Table) (rows int) {
	for _, t := range tables {
		rows += len(t.Rows)
	}
	return rows
}
