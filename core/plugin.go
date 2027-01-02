// Package core has what a program with only the models of a site needs from GoTail.
package core

import (
	"errors"
	"reflect"

	"gorm.io/gorm"

	"gotail.org/internal/references"
)

// Plugin is for a program that has the models of your site and no gotail.New, such as an API of its own:
//
//	db.Use(core.Plugin{})
//
// With it, db.Where("authors", ada) finds books there as well. Pages need nothing for that.
// This package imports no more than the models do, or an API would bring the whole admin with it.
type Plugin struct{}

func (Plugin) Name() string { return "gotail:core" }

func (p Plugin) Initialize(db *gorm.DB) error {
	on, name := db.Callback(), p.Name()
	return errors.Join(
		on.Query().Before("*").Register(name, ask), on.Row().Before("*").Register(name, ask),
		on.Update().Before("*").Register(name, ask), on.Delete().Before("*").Register(name, ask),
	)
}

func ask(db *gorm.DB) {
	references.Ask(db, func(stmt *gorm.Statement) []*references.Lists {
		model := reflect.New(stmt.Schema.ModelType)
		_, isRegistered := model.Interface().(interface{ DisplayName() string })
		if _, isBuiltIn := model.Type().MethodByName("Base"); !isRegistered && !isBuiltIn { // a picture, a document or an account
			return nil
		}
		l, err := references.ListsOf(db, model.Interface(), stmt.Table, "")
		if _ = db.AddError(err); l == nil {
			return nil
		}
		return []*references.Lists{l}
	})
}
