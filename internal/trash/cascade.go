package trash

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/logs"
	"gotail.org/internal/stored"
)

// These find the columns that refer to a table with ON DELETE CASCADE, so that rows go with its rows.
const (
	cascadesPostgres = `SELECT child.relname AS "table", mine.attname AS "column", theirs.attname AS "to"
		FROM pg_constraint key
		JOIN pg_class child ON child.oid = key.conrelid
		JOIN pg_attribute mine ON mine.attrelid = key.conrelid AND mine.attnum = key.conkey[1]
		JOIN pg_attribute theirs ON theirs.attrelid = key.confrelid AND theirs.attnum = key.confkey[1]
		WHERE key.confrelid = to_regclass(?) AND key.confdeltype = 'c' AND cardinality(key.conkey) = 1 AND key.conparentid = 0
		ORDER BY 1, 2`
	// Unless a project switches foreign keys on, SQLite leaves such rows alone.
	cascadesSQLite = `SELECT child.name AS "table", key."from" AS "column", coalesce(key."to", 'id') AS "to"
		FROM sqlite_master child, pragma_foreign_key_list(child.name) key, pragma_foreign_keys here
		WHERE here.foreign_keys AND child.type = 'table' AND key."table" = ? COLLATE NOCASE AND key.on_delete = 'CASCADE'
		ORDER BY 1, 2`
)

// cascade reads the rows that the database deletes along with those of t, and with those in turn.
// seen are the rows that were read already.
func cascade(db *gorm.DB, t Table, seen map[identity]bool) (all []Table, err error) {
	db = db.Session(&gorm.Session{NewDB: true})
	query, name := cascadesSQLite, t.Name
	if isPostgres(db) {
		query, name = cascadesPostgres, db.Statement.Quote(t.Name)
	}
	var keys []struct{ Table, Column, To string }
	if err := db.Raw(query, name).Scan(&keys).Error; err != nil {
		return nil, fmt.Errorf("trash: looking for what belongs to %s: %w", t.Name, err)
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
			rows, err := Read(db.Table(key.Table).Where(clause.IN{Column: key.Column, Values: some}))
			if err != nil {
				return nil, err
			}
			rows.Rows = slices.DeleteFunc(rows.Rows, func(row []stored.Value) bool { return seen[identityOf(rows.Name, row)] })
			if len(rows.Rows) == 0 {
				continue
			}
			below, err := cascade(db, rows, seen)
			if err != nil {
				return nil, err
			}
			all = append(append(all, rows), below...)
		}
	}
	return all, nil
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

// WriteBelongings puts back the rows that the database had deleted along with e. One stays away
// when its place is taken, or when something else that it refers to is gone. The log says so.
func (e *Entry) WriteBelongings(tx *gorm.DB) {
	left, before := e.Belongings, 0
	for count(left) != before { // the first of them may refer to a later one
		before = count(left)
		var refused []Table
		for _, t := range left {
			refused = append(refused, t.writeSome(tx)...)
		}
		left = refused
	}
	lost := map[string]int{}
	for _, t := range left {
		lost[t.Name] += len(t.Rows)
	}
	for _, t := range left {
		if n, isNew := lost[t.Name]; isNew {
			logs.Default().Warn("gotail trash: rows of the project could not come back", "of", e.Title, "table", t.Name, "rows", n, "error", t.Write(tx, nil, ""))
			delete(lost, t.Name)
		}
	}
}

func count(tables []Table) (rows int) {
	for _, t := range tables {
		rows += len(t.Rows)
	}
	return rows
}

// writeSome returns the rows that the database refuses.
func (t Table) writeSome(tx *gorm.DB) []Table {
	if t.Write(tx, nil, "") == nil {
		return nil
	}
	if len(t.Rows) == 1 {
		return []Table{t}
	}
	first, second := t, t
	first.Rows, second.Rows = t.Rows[:len(t.Rows)/2], t.Rows[len(t.Rows)/2:]
	return append(first.writeSome(tx), second.writeSome(tx)...)
}
