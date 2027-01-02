// Package references keeps one table for all lists of a project: story 3 has 7 in authors, and "News" in topics. The list itself stays where
// it is, with its order. This is only the index for it, as at the end of a book, or the database would have to read every story to find those
// of one author. The database keeps it in step by itself, see rules.go.
package references

import (
	"cmp"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// Reference is one value in one list. The key finds the lines of a row, and the index the rows with a value. Both have everything, or SQLite
// takes the wrong one.
type Reference struct {
	OwnerTable string `gorm:"primaryKey;index:idx_gotail_references_value,priority:3"`
	OwnerID    uint   `gorm:"primaryKey;autoIncrement:false;index:idx_gotail_references_value,priority:4"`
	Field      string `gorm:"primaryKey;index:idx_gotail_references_value,priority:2"` // its column
	Value      string `gorm:"primaryKey;index:idx_gotail_references_value,priority:1"` // of a choice, or the ID of what it refers to
}

const table = "gotail_references"

func (Reference) TableName() string { return table }

// Lists are the fields of one model that have several values.
type Lists struct {
	Owner  string // the table that a query names, which is the same for all types of pages
	Table  string // where the lists are
	key    string
	fields []*schema.Field
}

// ListsOf returns nil for a model without any.
func ListsOf(db *gorm.DB, model any, name, owner string) (*Lists, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.ParseWithSpecialTableName(model, name); err != nil {
		return nil, err
	}
	l := &Lists{Owner: cmp.Or(owner, stmt.Schema.Table), Table: stmt.Schema.Table}
	for _, f := range stmt.Schema.Fields {
		if isList(f) {
			l.fields = append(l.fields, f)
		}
	}
	key := stmt.Schema.PrioritizedPrimaryField
	if len(l.fields) == 0 || key == nil || key.GORMDataType != schema.Uint && key.GORMDataType != schema.Int {
		return nil, nil
	}
	l.key = key.DBName
	return l, nil
}

// isList reports whether f is stored as a list that the database can read. A project that stores one in a way of its own compares it itself.
func isList(f *schema.Field) bool {
	_, isJSON := f.Serializer.(schema.JSONSerializer)
	return f.DBName != "" && formfield.NeedsColumn(f.FieldType) && (f.Serializer == nil || isJSON && f.FieldType.Elem().Kind() != reflect.Uint8) // which JSON makes one text of
}

// textOf is a value as the database has it in the table: what it finds in the JSON of the list.
func textOf(f *schema.Field, v reflect.Value) string {
	if f.Serializer == nil {
		return formfield.ChoiceValue(v)
	}
	one := reflect.New(f.FieldType.Elem()).Elem() // whose JSON may be another one than its value
	if isText := v.Kind() == reflect.String; isText == (one.Kind() == reflect.String) {
		one.Set(v.Convert(one.Type()))
	} else if given, err := json.Marshal(formfield.ChoiceValue(v)); err != nil || formfield.SetChoice(one, given) != nil {
		return formfield.ChoiceValue(v)
	}
	stored, err := json.Marshal(one.Interface())
	if text := ""; err != nil || json.Unmarshal(stored, &text) == nil {
		return cmp.Or(text, formfield.ChoiceValue(v))
	}
	return string(stored)
}

// Book is the plugin of GORM that finds things by the table, and that makes its rules.
type Book struct {
	known atomic.Pointer[[]*Lists]
	other func(stmt *gorm.Statement) []*Lists // see Ask
}

const name = "gotail:references"

func (*Book) Name() string { return name }

func (b *Book) Initialize(db *gorm.DB) error {
	on := db.Callback()
	return errors.Join(
		on.Query().Before("*").Register(name, b.find),
		on.Row().Before("*").Register(name, b.find),
		on.Update().Before("*").Register(name, b.find),
		on.Delete().Before("*").Register(name, b.find),
	)
}

// Use returns the book of db and of all handles that come from it.
func Use(db *gorm.DB) (*Book, error) {
	if b, ok := db.Plugins[name].(*Book); ok {
		return b, nil
	}
	b := &Book{}
	return b, db.Use(b)
}

// Ask is for a program that has the models of the project and no gotail.New, and so no book. It lets one statement ask for these lists.
func Ask(db *gorm.DB, of func(stmt *gorm.Statement) []*Lists) {
	if db.Plugins[name] == nil {
		(&Book{other: of}).find(db)
	}
}

// Know tells the book about the lists of the project.
func (b *Book) Know(all []*Lists) { b.known.Store(&all) }

// of are the lists of the table that a statement is about.
func (b *Book) of(stmt *gorm.Statement) (all []*Lists) {
	if b.other != nil {
		return b.other(stmt)
	}
	if known := b.known.Load(); known != nil {
		for _, l := range *known {
			if l.Owner == stmt.Schema.Table {
				all = append(all, l)
			}
		}
	}
	return all
}

var targets sync.Map // of reflect.Type

// Refers says to which table the values of type T refer. The project may have its own model for it, with another table.
func Refers[T any](to func() string) { targets.Store(reflect.TypeFor[T](), to) }

// TargetOf returns the table that a field of type t refers to, or "".
func TargetOf(t reflect.Type) string {
	if to, ok := targets.Load(t); ok {
		return to.(func() string)()
	}
	if t.Kind() != reflect.Uint {
		return ""
	}
	switch ref := reflect.Zero(t).Interface().(type) {
	case interface{ SnippetTable() string }:
		return ref.SnippetTable()
	case interface{ PageTypes() []string }:
		return "gotail_pages"
	}
	return ""
}
