package instead

import (
	"context"
	"database/sql/driver"
	"maps"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/together"
)

// Copy is a statement to look at, which leaves the one of GORM as it is. Its model is an empty one: GORM writes into that what an Update
// has for it.
func Copy(stmt *gorm.Statement) *gorm.Statement {
	return &gorm.Statement{
		DB: stmt.DB, Context: stmt.Context, ConnPool: stmt.ConnPool, Schema: stmt.Schema, Table: stmt.Table, Clauses: maps.Clone(stmt.Clauses), Unscoped: stmt.Unscoped,
		Model: stmt.Model, ReflectValue: stmt.ReflectValue, Dest: stmt.Dest, Selects: stmt.Selects, Omits: stmt.Omits, SkipHooks: stmt.SkipHooks,
	}
}

// AboutEarly is About for somebody who only reads the rows before the statement has its turn.
func AboutEarly(stmt *gorm.Statement) (rows func(db *gorm.DB) *gorm.DB, err error) {
	return About(Copy(stmt))
}

// Assignments is what an Update writes. It tells the model of the project nothing yet.
func Assignments(stmt *gorm.Statement) clause.Set {
	own, blank := Copy(stmt), reflect.New(stmt.Schema.ModelType)
	own.Clauses, own.Model, own.ReflectValue = map[string]clause.Clause{}, blank.Interface(), blank.Elem()
	return callbacks.ConvertToAssignments(own)
}

// Seen has the rows that the project has seen, by their keys, with what its signal has changed in them.
type Seen map[any]map[string]reflect.Value

// Look lets the project see a row, a struct with everything that is going to be stored. isSeen is false for a type that nobody can copy.
func (s Seen) Look(ctx context.Context, model *schema.Schema, row reflect.Value, signal func() error) (isSeen bool, err error) {
	if !together.CanCopy(row.Type()) {
		return false, nil
	}
	before := reflect.New(row.Type()).Elem()
	together.Copy(before, row)
	if err := signal(); err != nil {
		return false, err
	}
	changed := map[string]reflect.Value{}
	for _, f := range model.Fields {
		if f.DBName == "" {
			continue
		}
		if now := f.ReflectValueOf(ctx, row); !Same(f.ReflectValueOf(ctx, before).Interface(), now.Interface()) {
			changed[f.DBName] = now
		}
	}
	key, _ := model.PrioritizedPrimaryField.ValueOf(ctx, row)
	s[key] = changed
	return true, nil
}

// Same reports whether two values of a field are equal, at least for the database: blocks look different once somebody has read them.
func Same(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	one, ok := a.(driver.Valuer)
	other, also := b.(driver.Valuer)
	if !ok || !also || IsNothing(a) || IsNothing(b) {
		return false
	}
	first, err := one.Value()
	second, failed := other.Value()
	return err == nil && failed == nil && reflect.DeepEqual(first, second)
}

// Give puts what the signal has changed into the same row, which was read once more, and reports whether the project has seen it.
func (s Seen) Give(ctx context.Context, model *schema.Schema, row reflect.Value) (isSeen bool) {
	key, _ := model.PrioritizedPrimaryField.ValueOf(ctx, row)
	changed, isSeen := s[key]
	for column, value := range changed {
		model.LookUpField(column).ReflectValueOf(ctx, row).Set(value)
	}
	return isSeen
}
