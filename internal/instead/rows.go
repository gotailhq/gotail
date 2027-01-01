package instead

import (
	"errors"
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"

	"gotail.org/internal/refusal"
)

// Rows does what a statement of GORM wants with a table of GoTail's own, one row at a time and with the checks that belong to it. The type of
// a field in T gives its clauses to GORM. Nothing is stored when one of the rows is refused.
type Rows[T any] struct {
	// In runs fn in the transaction of a statement. It is for a table where one row depends on others, and may be nil.
	In     func(db *gorm.DB, fn func(tx *gorm.DB) error) error
	Add    func(db *gorm.DB, end *End, row *T) error
	Change func(db *gorm.DB, end *End, row, before *T) error
	Remove func(db *gorm.DB, end *End, row *T) error
}

func (r Rows[T]) Creates() []clause.Interface { return r.clause(r.create) }
func (r Rows[T]) Updates() []clause.Interface { return r.clause(r.update) }
func (r Rows[T]) Deletes() []clause.Interface { return r.clause(r.delete) }

func (r Rows[T]) clause(do func(stmt *gorm.Statement, db *gorm.DB, end *End) (int64, error)) []clause.Interface {
	return []clause.Interface{rowClause[T]{in: r.In, do: do}}
}

type rowClause[T any] struct {
	Clause
	in func(db *gorm.DB, fn func(tx *gorm.DB) error) error
	do func(stmt *gorm.Statement, db *gorm.DB, end *End) (int64, error)
}

const isOwn = "gotail:own"

// Own is a handle for the statements of GoTail itself, which store rows as they are.
func Own(db *gorm.DB) *gorm.DB { return db.Set(isOwn, true).Session(&gorm.Session{}) }

func IsOwn(db *gorm.DB) bool {
	is, _ := db.Get(isOwn)
	return is == true
}

func (c rowClause[T]) ModifyStatement(stmt *gorm.Statement) {
	if IsOwn(stmt.DB) || stmt.DB.Error != nil || stmt.DB.DryRun || stmt.SQL.Len() > 0 || stmt.Table != stmt.Schema.Table || stmt.Schema.ModelType != reflect.TypeFor[T]() {
		return
	}
	Do(stmt, func(db *gorm.DB, end *End) (n int64, err error) {
		in := c.in
		if in == nil {
			in = func(db *gorm.DB, fn func(tx *gorm.DB) error) error {
				return db.Transaction(func(tx *gorm.DB) error {
					if tx.Dialector.Name() == "sqlite" { // refuses a transaction that reads first, when another has saved since
						if err := tx.Exec("UPDATE ? SET id = id WHERE 1 = 0", clause.Table{Name: stmt.Table}).Error; err != nil {
							return err
						}
					}
					return fn(tx)
				})
			}
		}
		err = in(Own(db), func(tx *gorm.DB) error {
			n, err = c.do(stmt, tx, end)
			return err
		})
		return n, err
	})
}

func (r Rows[T]) create(stmt *gorm.Statement, db *gorm.DB, end *End) (n int64, err error) {
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if len(conflict.DoUpdates) > 0 || conflict.UpdateAll && len(conflict.Columns) > 0 {
		return 0, fmt.Errorf("gotail: a Create cannot change the %s that it is in conflict with: read that, change it and save it", stmt.Schema.Name)
	}
	var rows []*T
	for v := range RowsOf(stmt) {
		if v.Kind() != reflect.Struct || !v.CanAddr() {
			return 0, fmt.Errorf("gotail: Create needs a pointer to a %s, or a list of them", stmt.Schema.Name)
		}
		rows = append(rows, v.Addr().Interface().(*T))
	}
	before, ids := make([]T, len(rows)), make([]uint, len(rows))
	for i, row := range rows {
		before[i] = *row
	}
	defer func() {
		for i, row := range rows {
			if err != nil { // or the next try would look like a row that is there
				*row = before[i]
			}
		}
	}()
	id := func(row *T) uint {
		v, _ := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, reflect.ValueOf(row).Elem())
		return v.(uint)
	}
	for i, row := range rows {
		var stored []T
		if conflict.UpdateAll && id(row) != 0 { // Save with a list, or with an ID that is not there
			if err := db.Where("id = ?", id(row)).Find(&stored).Error; err != nil {
				return 0, err
			}
		}
		if len(stored) > 0 {
			err = r.Change(db, end, row, &stored[0])
		} else {
			err = r.Add(db, end, row)
		}
		var refused *refusal.Error
		if conflict.DoNothing && errors.As(err, &refused) && refused.Taken {
			*row, err = before[i], nil
			continue
		}
		if err != nil {
			return 0, err
		}
		ids[i] = id(row)
		n++
	}
	ReturnIDs(stmt, ids)
	return n, nil
}

func (r Rows[T]) update(stmt *gorm.Statement, db *gorm.DB, end *End) (int64, error) {
	set := callbacks.ConvertToAssignments(stmt) // It also tells the model, and says in the conditions which row a Save is about.
	rows, err := r.about(stmt, db)
	if err != nil || len(set) == 0 {
		return 0, err
	}
	for _, before := range rows {
		row := before
		into := reflect.ValueOf(&row).Elem()
		for _, a := range set {
			switch a.Value.(type) {
			case clause.Expression, *gorm.DB:
				return 0, fmt.Errorf("gotail: %q needs a value, and not one that the database calculates", a.Column.Name)
			}
			if err := stmt.Schema.LookUpField(a.Column.Name).Set(stmt.Context, into, a.Value); err != nil {
				return 0, err
			}
		}
		if err := r.Change(db, end, &row, &before); err != nil {
			return 0, err
		}
		key := stmt.Schema.PrioritizedPrimaryField
		for v := range RowsOf(stmt) { // db.Save(&row) and db.Model(&row).Update see what is stored
			if v.Kind() != reflect.Struct || !v.CanAddr() || !v.FieldByIndex(key.StructField.Index).Equal(into.FieldByIndex(key.StructField.Index)) {
				continue
			}
			for _, a := range set {
				at := stmt.Schema.LookUpField(a.Column.Name).StructField.Index
				v.FieldByIndex(at).Set(into.FieldByIndex(at))
			}
		}
	}
	return int64(len(rows)), nil
}

func (r Rows[T]) delete(stmt *gorm.Statement, db *gorm.DB, end *End) (int64, error) {
	rows, err := r.about(stmt, db)
	if err != nil {
		return 0, err
	}
	for i := range rows {
		if err := r.Remove(db, end, &rows[i]); err != nil {
			return 0, err
		}
	}
	return int64(len(rows)), nil
}

func (r Rows[T]) about(stmt *gorm.Statement, db *gorm.DB) (rows []T, err error) {
	about, err := About(stmt)
	if err != nil {
		return nil, err
	}
	q := about(db).Order("id")
	if db.Dialector.Name() == "postgres" { // or what somebody else changes at this moment would get lost
		q = q.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})
	}
	return rows, q.Find(&rows).Error
}
