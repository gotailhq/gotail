package instead

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/together"
)

// The signal BeforeSave comes before anything is locked. It may save something itself: on SQLite only one can write at a time, and whoever
// changes a page locks all of them, so it would wait for the very statement that waits for it.

// Reading is a handle for what has to be read for that. The transaction that GORM has begun for a statement reads nothing, because SQLite
// refuses one to write that has read before somebody else has saved. It returns nil when all connections are in use: several statements would
// wait for each other for ever. Then the signal comes later, as if nothing had been read.
func Reading(stmt *gorm.Statement) *gorm.DB {
	db := Handle(stmt)
	if !IsGORMs(stmt) {
		return db
	}
	db.Statement.ConnPool = stmt.DB.Config.ConnPool
	var pool *sql.DB
	pool, err := db.DB()
	if err != nil {
		return nil
	}
	if now := pool.Stats(); now.MaxOpenConnections > 0 && now.InUse >= now.MaxOpenConnections {
		return nil
	}
	return db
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
