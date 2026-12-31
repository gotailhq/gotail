// Package unique finds a value that is taken before the database refuses it.
package unique

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
	"gotail.org/internal/refusal"
)

var notDeleted = regexp.MustCompile(`(?i)^\W*deleted_at\W+is\s+null\W*$`)

// Check refuses item when another row has its values in a unique index. A row is called
// what, such as "page". Indexes of an expression, or of some rows only, are left out.
func Check(db *gorm.DB, item any, what string) error {
	row := reflect.ValueOf(item).Elem()
	return check(db, item, what, false, func(f *schema.Field) (any, bool) {
		value, isZero := f.ValueOf(db.Statement.Context, row)
		stored, err := driver.DefaultParameterConverter.ConvertValue(value)
		if err != nil {
			return nil, false
		}
		return stored, isZero || stored == "" // a pointer to it is not zero
	})
}

// CheckStored is Check for a row of which one knows what the database has for each column. Nobody has it in a form, so the
// error says which value it is.
func CheckStored(db *gorm.DB, model any, column func(name string) any, what string) error {
	return check(db, model, what, true, func(f *schema.Field) (any, bool) {
		value := column(f.DBName)
		return value, value == ""
	})
}

// Fields are the Go names of the fields of item that are in a unique index, alone or with others. A copy of its row cannot have the
// same values there.
func Fields(db *gorm.DB, item any) (map[string]bool, error) {
	_, indexes, err := indexesOf(db, item)
	names := map[string]bool{}
	for _, index := range indexes {
		for _, f := range index.Fields {
			names[f.Name] = true
		}
	}
	return names, err
}

func indexesOf(db *gorm.DB, item any) (model *schema.Schema, indexes []*schema.Index, err error) {
	model, err = schema.Parse(item, &sync.Map{}, db.NamingStrategy) // ParseIndexes writes to it
	if err != nil {
		return nil, nil, err
	}
	for _, index := range model.ParseIndexes() {
		if index.Class == "UNIQUE" {
			indexes = append(indexes, index)
		}
	}
	for _, constraint := range model.ParseUniqueConstraints() {
		indexes = append(indexes, &schema.Index{Class: "UNIQUE", Fields: []schema.IndexOption{{Field: constraint.Field}}})
	}
	return model, indexes, nil
}

// check gets from valueOf what the row has in a field, and whether that is as good as nothing.
func check(db *gorm.DB, item any, what string, saysValue bool, valueOf func(f *schema.Field) (any, bool)) error {
	db = db.Session(&gorm.Session{})
	model, indexes, err := indexesOf(db, item)
	if err != nil {
		return err
	}
	for _, index := range indexes {
		if index.Where != "" && !notDeleted.MatchString(index.Where) {
			continue
		}
		same, empty := sameValues(index, valueOf)
		if same == nil {
			continue
		}
		if id := model.PrioritizedPrimaryField; id != nil {
			if value, isNew := valueOf(id); !isNew {
				same = append(same, clause.Neq{Column: id.DBName, Value: value})
			}
		}
		if index.Where != "" {
			same = append(same, clause.Expr{SQL: index.Where})
		}
		var rows, visible int64
		if err := db.Unscoped().Model(item).Clauses(clause.Where{Exprs: same}).Count(&rows).Error; err != nil {
			return err
		}
		if rows == 0 {
			continue
		}
		if err := db.Model(item).Clauses(clause.Where{Exprs: same}).Count(&visible).Error; err != nil {
			return err
		}
		value := ""
		if saysValue && len(index.Fields) == 1 {
			is, _ := valueOf(index.Fields[0].Field)
			value = fmt.Sprintf(" “%.60s”", fmt.Sprint(is))
		}
		return taken(index, what, value, empty, visible == 0)
	}
	return nil
}

// sameValues looks for a row with the same values, or returns nil when nothing can equal them.
func sameValues(index *schema.Index, valueOf func(f *schema.Field) (any, bool)) (same []clause.Expression, empty bool) {
	empty = true
	for _, f := range index.Fields {
		value, isZero := valueOf(f.Field)
		if f.Expression != "" || value == nil {
			return nil, false
		}
		same = append(same, clause.Eq{Column: f.DBName, Value: value})
		empty = empty && isZero
	}
	return same, empty
}

func taken(index *schema.Index, what, is string, empty, deleted bool) error {
	labels := make([]string, len(index.Fields))
	for i, f := range index.Fields {
		labels[i] = formfield.Label(f.StructField)
	}
	value, owner := strings.Join(labels, " and "), "another "+what
	if len(labels) > 1 {
		value = "The combination of " + value
	}
	if deleted {
		owner = "a deleted " + what
	}
	field := formfield.Name(index.Fields[0].StructField)
	if empty {
		return refusal.Taken(field, "Only one %s can be without %s, and there is one already.", what, value)
	}
	return refusal.Taken(field, "%s%s is already taken by %s.", value, is, owner)
}
