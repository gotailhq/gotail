// Package unique finds a value that is taken before the database refuses it.
package unique

import (
	"database/sql/driver"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/gotailhq/gotail/internal/formfield"
	"github.com/gotailhq/gotail/internal/refusal"
)

var notDeleted = regexp.MustCompile(`(?i)^\W*deleted_at\W+is\s+null\W*$`)

// Check refuses item when another row has its values in a unique index. A row is called
// what, such as "page". Indexes of an expression, or of some rows only, are left out.
func Check(db *gorm.DB, item any, what string) error {
	db = db.Session(&gorm.Session{})
	model, err := schema.Parse(item, &sync.Map{}, db.NamingStrategy) // ParseIndexes writes to it
	if err != nil {
		return err
	}
	indexes := model.ParseIndexes()
	for _, constraint := range model.ParseUniqueConstraints() {
		indexes = append(indexes, &schema.Index{Class: "UNIQUE", Fields: []schema.IndexOption{{Field: constraint.Field}}})
	}
	row := reflect.ValueOf(item).Elem()
	for _, index := range indexes {
		if index.Class != "UNIQUE" || index.Where != "" && !notDeleted.MatchString(index.Where) {
			continue
		}
		same, empty := sameValues(db, index, row)
		if same == nil {
			continue
		}
		if id := model.PrioritizedPrimaryField; id != nil {
			if value, isNew := id.ValueOf(db.Statement.Context, row); !isNew {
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
		return taken(index, what, empty, visible == 0)
	}
	return nil
}

// sameValues looks for a row with the values of row, or returns nil when nothing can equal them.
func sameValues(db *gorm.DB, index *schema.Index, row reflect.Value) (same []clause.Expression, empty bool) {
	empty = true
	for _, f := range index.Fields {
		value, zero := f.ValueOf(db.Statement.Context, row)
		stored, err := driver.DefaultParameterConverter.ConvertValue(value)
		if f.Expression != "" || stored == nil || err != nil {
			return nil, false
		}
		same = append(same, clause.Eq{Column: f.DBName, Value: stored})
		empty = empty && zero
	}
	return same, empty
}

func taken(index *schema.Index, what string, empty, deleted bool) error {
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
	return refusal.Taken(field, "%s is already taken by %s.", value, owner)
}
