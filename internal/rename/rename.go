// Package rename gives fields their new names where their content is kept besides their table: in drafts, in old versions and in
// the trash bin.
package rename

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/versioning"
	"gotail.org/internal/migrate"
	"gotail.org/internal/stored"
	"gotail.org/internal/trash"
)

// Columns gives the values of a row, or of a draft, the new names of their columns.
func Columns(values map[string]stored.Value, fields []migrate.Rename) {
	for _, f := range fields {
		move(values, f.Was, f.Is, isNothing)
	}
}

// move gives a value its new name. What somebody has written under that already stays there. When it is empty and there is
// nothing else, it goes: so a draft does not empty a field that it has never known.
func move[V any](values map[string]V, was, is string, isEmpty func(V) bool) (isChanged bool) {
	now, hasNow := values[is]
	old, has := values[was]
	if hasNow && !isEmpty(now) || !hasNow && !has {
		return false
	}
	delete(values, is)
	if has {
		values[is] = old
		delete(values, was)
	}
	return true
}

// MayHave is a condition for the rows that may have one of the names in a column with JSON.
func MayHave(db *gorm.DB, column string, fields []migrate.Rename) *gorm.DB {
	either := db.Session(&gorm.Session{NewDB: true}).Where("1 = 0")
	for _, f := range fields {
		for _, name := range []string{f.Was, f.Is} {
			either = either.Or("CAST("+column+" AS text) LIKE ?", `%"`+name+`"%`)
		}
	}
	return either
}

// Stored renames the fields in the old versions of a type, and in the rows of its table that are in the trash bin. inside does
// so in what else is in an entry of the trash, and may be nil.
func Stored(db *gorm.DB, contentType string, r migrate.Renames, inside func(e *trash.Entry) error) error {
	if err := inVersions(db, contentType, r.Fields); err != nil {
		return fmt.Errorf("renaming fields in the versions of %s: %w", contentType, err)
	}
	if err := inTrash(db, r, inside); err != nil {
		return fmt.Errorf("renaming fields in the trash: %w", err)
	}
	return nil
}

// inVersions changes a few hundred at a time. There may be a hundred thousand.
func inVersions(db *gorm.DB, contentType string, fields []migrate.Rename) error {
	whole := "%s"
	if db.Dialector.Name() == "postgres" {
		whole = "CAST(%s AS jsonb)"
	}
	var all []uint
	if err := db.Model(&versioning.Revision{}).Where("content_type = ?", contentType).Order("id").Pluck("id", &all).Error; err != nil {
		return err
	}
	for some := range slices.Chunk(all, 300) {
		var versions []versioning.Revision
		if err := db.Select("id", "data").Find(&versions, some).Error; err != nil {
			return err
		}
		var ids []uint
		var cases strings.Builder
		var args []any
		for _, v := range versions {
			var values map[string]json.RawMessage
			if json.Unmarshal(v.Data, &values) != nil {
				continue
			}
			isChanged := false
			for _, f := range fields {
				was := "" // it may have been the name in Go, such as SubTitle for sub_title
				for key := range values {
					if key != f.Form && f.Before == db.NamingStrategy.ColumnName("", key) {
						was = key
					}
				}
				isChanged = move(values, was, f.Form, isNoJSON) || isChanged
			}
			if !isChanged {
				continue
			}
			data, err := json.Marshal(values)
			if err != nil {
				return err
			}
			ids, args = append(ids, v.ID), append(args, v.ID, string(data))
			cases.WriteString(" WHEN ? THEN ?")
		}
		if len(ids) == 0 {
			continue
		}
		set := fmt.Sprintf(whole, "CASE id"+cases.String()+" END")
		if err := db.Exec("UPDATE gotail_revisions SET data = "+set+" WHERE id IN ?", append(args, ids)...).Error; err != nil {
			return err
		}
	}
	return nil
}

func inTrash(db *gorm.DB, r migrate.Renames, inside func(e *trash.Entry) error) error {
	var ids []uint
	old := db.Model(&trash.Entry{}).Where(MayHave(db, "data", r.Fields)).Or(MayHave(db, "belongings", r.Fields))
	if err := old.Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		e, err := trash.Find(db, id)
		if err != nil {
			return err
		}
		for _, tables := range [][]trash.Table{e.Data, e.Belongings} {
			for i := range tables {
				if tables[i].Name == r.Table {
					tables[i].Change(func(row map[string]stored.Value) { Columns(row, r.Fields) })
				}
			}
		}
		if inside != nil {
			if err := inside(e); err != nil {
				return err
			}
		}
		if err := db.Model(e).Select("Data", "Belongings").Updates(e).Error; err != nil {
			return err
		}
	}
	return nil
}

func isNoJSON(v json.RawMessage) bool {
	return slices.Contains([]string{"", "null", `""`, "0", `"0"`, "false", "[]", "{}", `{"items":[]}`, `{"items": []}`}, string(v))
}

// isNothing reports whether v is what a field has that nobody has filled in.
func isNothing(v stored.Value) bool {
	switch x := v.Any().(type) {
	case time.Time:
		return x.Year() <= 1
	case string:
		return isNoJSON(json.RawMessage(strings.Trim(x, "0."))) || strings.HasPrefix(x, "0001-01-01") || strings.HasSuffix(x, " BC")
	case []byte:
		return isNoJSON(x)
	default:
		return x == nil || x == int64(0) || x == float64(0) || x == false
	}
}
