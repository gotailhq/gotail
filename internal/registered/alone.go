package registered

import (
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/instead"
)

// withoutOuter lets GORM begin no transaction for a page, an account or a new file, when there is a limit for the connections. GoTail begins
// one itself, after BeforeSave. That signal may ask the database, and would wait for a second connection while GORM holds the first: a few
// saves at once would wait for each other for ever, and everybody else with them.
func withoutOuter(isNew bool) func(db *gorm.DB) {
	return func(db *gorm.DB) {
		stmt := db.Statement
		if db.Error != nil || stmt.Schema == nil || db.SkipDefaultTransaction || stmt.SQL.Len() > 0 || instead.IsGoTails(db) || hasMore(stmt) {
			return
		}
		switch reflect.New(stmt.Schema.ModelType).Interface().(type) {
		case page.PageInterface, *page.BasePage, auth.UserModel:
		case media.ImageModel, media.DocumentModel:
			if media.IsPlain(stmt, isNew) {
				return
			}
		default:
			return
		}
		if pool, err := db.DB(); err != nil || pool.Stats().MaxOpenConnections == 0 {
			return
		}
		own := *db.Config
		own.SkipDefaultTransaction = true
		db.Config = &own
	}
}

// hasMore reports whether a save is more than the row itself: a method of the model may save something, and so does GORM with what the row
// refers to. All of that belongs into one transaction.
func hasMore(stmt *gorm.Statement) bool {
	s := stmt.Schema
	if s.BeforeCreate || s.AfterCreate || s.BeforeUpdate || s.AfterUpdate || s.BeforeSave || s.AfterSave {
		return true
	}
	var along []*schema.Field
	for _, f := range s.Fields {
		if s.Relationships.Relations[f.Name] != nil {
			along = append(along, f)
		}
	}
	for _, given := range []any{stmt.Dest, stmt.Model} {
		v := reflect.ValueOf(given)
		for v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		if k := v.Kind(); len(along) == 0 || k != reflect.Struct && k != reflect.Slice && k != reflect.Array {
			continue
		}
		for row := range instead.RowsIn(v) {
			if row.Kind() != reflect.Struct || row.Type() != s.ModelType {
				return true
			}
			for _, f := range along {
				if _, isZero := f.ValueOf(stmt.Context, row); !isZero {
					return true
				}
			}
		}
	}
	return false
}
