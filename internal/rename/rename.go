// Package rename changes fields where their content is kept besides their table: in drafts, in old versions and in the trash bin.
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

// Columns gives the values of a row, or of a draft, the new names of their columns, and those that became a day what they are now.
func Columns(values map[string]stored.Value, c migrate.Changes) {
	for _, f := range c.Fields {
		move(values, f.Was, f.Is, isNothing)
	}
	for _, d := range c.Days {
		if v, has := values[d.Column]; has {
			values[d.Column] = dayOf(v, d)
		}
	}
}

// dayOf changes the value of a field that has become a day, or was one. In the trash bin it is the text that the database had for it.
func dayOf(v stored.Value, d migrate.Day) stored.Value {
	if v.Time != nil {
		return stored.Value{Time: new(d.Of(*v.Time))}
	}
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999-07", time.DateOnly} {
		if v.Text == nil {
			break
		}
		if t, err := time.Parse(layout, *v.Text); err == nil {
			return stored.Value{Text: new(d.Of(t).Format("2006-01-02 15:04:05-07:00"))}
		}
	}
	return v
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

// MayHave is a condition for the rows that may have one of the fields in a column with JSON.
func MayHave(db *gorm.DB, column string, c migrate.Changes) *gorm.DB {
	var names []string
	for _, f := range c.Fields {
		names = append(names, f.Was, f.Is)
	}
	for _, d := range c.Days {
		names = append(names, d.Column)
	}
	either := db.Session(&gorm.Session{NewDB: true}).Where("1 = 0")
	for _, name := range names {
		either = either.Or("CAST("+column+" AS text) LIKE ?", `%"`+name+`"%`)
	}
	return either
}

// Stored changes the fields in the old versions of a type, and in the rows of its table that are in the trash bin. inside does
// so in what else is in an entry of the trash, and may be nil.
func Stored(db *gorm.DB, contentType string, c migrate.Changes, inside func(e *trash.Entry) error) error {
	if len(c.Fields) > 0 { // a version has a day as somebody typed it
		if err := inVersions(db, contentType, c.Fields); err != nil {
			return fmt.Errorf("renaming fields in the versions of %s: %w", contentType, err)
		}
	}
	if err := inTrash(db, c, inside); err != nil {
		return fmt.Errorf("changing fields in the trash: %w", err)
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
	// A version that was made before GoTail noted the columns has the names of those after it.
	var later versioning.Revision
	if err := db.Select("columns").Where("content_type = ? AND columns IS NOT NULL", contentType).Order("id").Limit(1).Find(&later).Error; err != nil {
		return err
	}
	for some := range slices.Chunk(all, 300) {
		var versions []versioning.Revision
		if err := db.Select("id", "data", "columns").Find(&versions, some).Error; err != nil {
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
			if len(v.Columns) == 0 {
				v.Columns = later.Columns
			}
			isChanged := false
			for _, f := range fields {
				was := "" // it may have been the name in Go, such as SubTitle for sub_title
				for key := range values {
					if column := v.ColumnOf(key, db.NamingStrategy); key != f.Form && (column == f.Before || column == f.Was) {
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

func inTrash(db *gorm.DB, c migrate.Changes, inside func(e *trash.Entry) error) error {
	var ids []uint
	old := db.Model(&trash.Entry{}).Where(MayHave(db, "data", c)).Or(MayHave(db, "belongings", c)).Or(MayHave(db, "referrers", c)).
		Or("kind = ?", trash.Rest) // which may have nothing but drafts, and those have the names in a text inside the JSON
	if err := old.Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		e, err := trash.Find(db, id)
		if err != nil {
			return err
		}
		change := func(t *trash.Table) {
			if t.Name == c.Table {
				t.Change(func(row map[string]stored.Value) { Columns(row, c) })
			}
		}
		for i := range e.Data {
			change(&e.Data[i])
		}
		for i := range e.Belongings {
			change(&e.Belongings[i])
		}
		for i := range e.Referrers {
			change(&e.Referrers[i].Table)
		}
		if inside != nil {
			if err := inside(e); err != nil {
				return err
			}
		}
		if err := db.Model(e).Select("Data", "Belongings", "Referrers").Updates(e).Error; err != nil {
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
