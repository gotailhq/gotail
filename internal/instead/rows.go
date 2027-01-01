package instead

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/refusal"
)

// Rows does what a statement of GORM wants with a table of GoTail's own, one row at a time and with the checks that belong to it. The type of
// a field in the model gives its clauses to GORM. T is a pointer to the model, or what several of them have in common. Nothing is stored
// when one of the rows is refused. Only Add, Change and Remove have to be there, for the clauses that are used.
type Rows[T any] struct {
	// Table is for a T that other tables may have as well.
	Table func() string
	// Before gets a statement ready while nothing is locked yet. isAsked says that the project has seen its rows.
	Before func(stmt *gorm.Statement, isNew bool) (isAsked bool, err error)
	// Ask lets the project see a row of an Update that Before could not know. It may be nil.
	Ask func(db *gorm.DB, end *End, row T) error
	// In runs fn in the transaction of a statement. It is for a table where one row depends on others.
	In     func(db *gorm.DB, fn func(tx *gorm.DB) error) error
	Add    func(db *gorm.DB, end *End, row T) error
	Change func(db *gorm.DB, end *End, row, before T) error
	Remove func(db *gorm.DB, end *End, row T) error
	// Besides gives row what an Update has for Field, which has no column: dest is the map or a pointer to the struct that it got. With
	// isAll, which is a Save, what is empty there is meant to be.
	Besides func(dest any, isAll bool, row T) error
	Field   string
}

func (r Rows[T]) Creates() []clause.Interface { return []clause.Interface{rowClause[T]{r, creating}} }
func (r Rows[T]) Updates() []clause.Interface { return []clause.Interface{rowClause[T]{r, updating}} }
func (r Rows[T]) Deletes() []clause.Interface { return []clause.Interface{rowClause[T]{r, deleting}} }

const (
	creating = iota
	updating
	deleting
)

type rowClause[T any] struct {
	Rows[T]
	what int
}

func (rowClause[T]) Name() string               { return "" }
func (rowClause[T]) Build(clause.Builder)       {}
func (rowClause[T]) MergeClause(*clause.Clause) {}

const isOwn = "gotail:own"

// Own is a handle for the statements of GoTail itself, which store rows as they are.
func Own(db *gorm.DB) *gorm.DB { return db.Set(isOwn, true).Session(&gorm.Session{}) }

func IsOwn(db *gorm.DB) bool {
	is, _ := db.Get(isOwn)
	return is == true
}

func (c rowClause[T]) ModifyStatement(stmt *gorm.Statement) {
	if IsOwn(stmt.DB) || stmt.DB.Error != nil || stmt.DB.DryRun || stmt.SQL.Len() > 0 || stmt.Table != stmt.Schema.Table || c.Table != nil && stmt.Table != c.Table() {
		return
	}
	if _, isOurs := reflect.New(stmt.Schema.ModelType).Interface().(T); !isOurs {
		return
	}
	Plain(stmt)
	giveBack := remember(stmt)
	var isAsked bool
	var err error
	if c.Before != nil && c.what != deleting {
		isAsked, err = c.Before(stmt, c.what == creating)
	}
	Do(stmt, func(db *gorm.DB, end *End) (n int64, _ error) {
		end.IsAsked = isAsked
		in := c.In
		if in == nil {
			in = func(db *gorm.DB, fn func(tx *gorm.DB) error) error { return Writing(db, stmt.Schema, fn) }
		}
		var change *updateOf[T]
		if err == nil && c.what == updating {
			if change, err = c.begin(stmt); err == nil && c.Ask != nil && !isAsked {
				err = c.look(change, end)
			}
		}
		if err == nil {
			err = in(Own(db), func(tx *gorm.DB) (err error) {
				switch c.what {
				case creating:
					n, err = c.create(stmt, tx, end)
				case updating:
					n, err = c.update(change, tx, end)
				default:
					n, err = c.delete(stmt, tx, end)
				}
				return err
			})
		}
		if err != nil {
			giveBack() // or the next try would look like a row that is there, or change something else
		}
		return n, err
	})
}

// Writing runs fn in a transaction that begins with a write to the table of s: SQLite refuses one that reads first, when another has saved
// since.
func Writing(db *gorm.DB, s *schema.Schema, fn func(tx *gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "sqlite" {
			key := clause.Column{Name: s.PrioritizedPrimaryField.DBName}
			if err := tx.Exec("UPDATE ? SET ? = ? WHERE 1 = 0", clause.Table{Name: s.Table}, key, key).Error; err != nil {
				return err
			}
		}
		return fn(tx)
	})
}

// remember notes what the structs of the project have now.
func remember(stmt *gorm.Statement) (giveBack func()) {
	var all []func()
	note := func(rows reflect.Value) {
		if k := rows.Kind(); k != reflect.Struct && k != reflect.Slice && k != reflect.Array {
			return
		}
		for row := range RowsIn(rows) {
			if row.Kind() == reflect.Struct && row.CanSet() {
				before := reflect.New(row.Type()).Elem()
				before.Set(row)
				all = append(all, func() { row.Set(before) })
			}
		}
	}
	note(stmt.ReflectValue)
	note(reflect.Indirect(reflect.ValueOf(stmt.Dest)))
	return func() { run(all) }
}

func (r Rows[T]) create(stmt *gorm.Statement, db *gorm.DB, end *End) (n int64, err error) {
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if len(conflict.DoUpdates) > 0 || conflict.UpdateAll && len(conflict.Columns) > 0 {
		return 0, fmt.Errorf("gotail: a Create cannot change the %s that it is in conflict with: read that, change it and save it", stmt.Schema.Name)
	}
	key := stmt.Schema.PrioritizedPrimaryField
	var ids []uint
	for v := range RowsOf(stmt) {
		if v.Kind() != reflect.Struct || !v.CanAddr() {
			return 0, fmt.Errorf("gotail: Create needs a pointer to a %s, or a list of them", stmt.Schema.Name)
		}
		before := reflect.New(v.Type()).Elem()
		before.Set(v)
		own, giveBack := end.Keep(stmt.Schema, v)
		row := own.Addr().Interface().(T)
		var stored []T
		if id, isNew := key.ValueOf(stmt.Context, v); conflict.UpdateAll && !isNew { // Save with a list, or with an ID that is not there
			if stored, err = r.find(stmt, db.Where(clause.Eq{Column: key.DBName, Value: id})); err != nil {
				return 0, err
			}
		}
		if len(stored) > 0 {
			err = r.Change(db, end, row, stored[0])
		} else {
			err = r.Add(db, end, row)
		}
		var refused *refusal.Error
		isThere := conflict.DoNothing && errors.As(err, &refused) && refused.Taken
		if err != nil && !isThere {
			return 0, err
		}
		if isThere {
			v.Set(before)
		} else {
			giveBack()
			n++
		}
		if id, _ := key.ValueOf(stmt.Context, v); key.FieldType.Kind() == reflect.Uint {
			ids = append(ids, id.(uint))
		}
	}
	ReturnIDs(stmt, ids)
	return n, nil
}

// updateOf is an Update, Updates or Save.
type updateOf[T any] struct {
	stmt   *gorm.Statement
	about  func(db *gorm.DB) *gorm.DB
	held   map[any]reflect.Value // by the project, as in db.Save(&row) and db.Model(&row)
	set    clause.Set
	dest   any
	isMap  bool
	isSave bool
	seen   Seen
}

func (r Rows[T]) begin(stmt *gorm.Statement) (*updateOf[T], error) {
	about, err := About(stmt)
	if err != nil {
		return nil, err
	}
	u := &updateOf[T]{stmt: stmt, about: about, held: map[any]reflect.Value{}, seen: Seen{}}
	u.isSave = reflect.TypeOf(stmt.Dest).Kind() == reflect.Pointer && stmt.Dest == stmt.Model && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0
	for v := range RowsOf(stmt) {
		if v.Kind() == reflect.Struct && v.CanAddr() {
			id, _ := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, v)
			u.held[id] = v
		}
	}
	u.set = callbacks.ConvertToAssignments(stmt) // It also tells the model, which may get another key.
	u.dest, u.isMap = valuesOf(stmt.Dest)
	return u, nil
}

// look lets the project see the rows while nothing is locked yet.
func (r Rows[T]) look(u *updateOf[T], end *End) error {
	db := Reading(u.stmt)
	if db == nil {
		return nil
	}
	rows, err := r.find(u.stmt, u.about(db).Order(byKey(u.stmt.Schema)))
	if err != nil {
		return err
	}
	for _, before := range rows {
		row, _, err := r.changed(u, before)
		if err == nil {
			_, err = u.seen.Look(u.stmt.Context, u.stmt.Schema, reflect.ValueOf(row).Elem(), func() error { return r.Ask(db, end, row) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// changed is a row with everything that the statement has for it.
func (r Rows[T]) changed(u *updateOf[T], before T) (row T, fields []*schema.Field, err error) {
	into := reflect.New(u.stmt.Schema.ModelType)
	into.Elem().Set(reflect.ValueOf(before).Elem())
	row = into.Interface().(T)
	for _, a := range u.set {
		f := u.stmt.Schema.LookUpField(a.Column.Name)
		if f == nil || f.DBName == "" {
			if u.isMap && r.Besides != nil && strings.EqualFold(a.Column.Name, r.Field) {
				continue
			}
			return row, nil, fmt.Errorf("gotail: %s has no field %q", u.stmt.Schema.Name, a.Column.Name)
		}
		switch a.Value.(type) {
		case clause.Expression, *gorm.DB:
			return row, nil, fmt.Errorf("gotail: %q needs a value, and not one that the database calculates", a.Column.Name)
		}
		if err := f.Set(u.stmt.Context, into.Elem(), a.Value); err != nil {
			return row, nil, err
		}
		fields = append(fields, f)
	}
	if r.Besides != nil {
		err = r.Besides(u.dest, u.isSave, row)
	}
	return row, fields, err
}

func (r Rows[T]) update(u *updateOf[T], db *gorm.DB, end *End) (int64, error) {
	if len(u.set) == 0 {
		return 0, nil
	}
	model, ctx := u.stmt.Schema, u.stmt.Context
	rows, err := r.locked(u.stmt, u.about(db))
	if err != nil {
		return 0, err
	}
	isAsked := end.IsAsked
	for _, before := range rows {
		row, fields, err := r.changed(u, before)
		if err != nil {
			return 0, err
		}
		into := reflect.ValueOf(row).Elem()
		end.IsAsked = u.seen.Give(ctx, model, into) || isAsked
		was, _ := model.PrioritizedPrimaryField.ValueOf(ctx, reflect.ValueOf(before).Elem())
		own, giveBack := end.Keep(model, into)
		if err := r.Change(db, end, own.Addr().Interface().(T), before); err != nil {
			return 0, err
		}
		giveBack()
		if u.isSave { // what a signal or a method of the project has changed as well
			fields = model.Fields
		}
		if v, isHeld := u.held[was]; isHeld {
			for _, f := range fields {
				if f.DBName != "" {
					f.ReflectValueOf(ctx, v).Set(f.ReflectValueOf(ctx, into))
				}
			}
		}
	}
	return int64(len(rows)), nil
}

// valuesOf is what an Update has got: a map, or a pointer to a struct.
func valuesOf(dest any) (values any, isMap bool) {
	switch given := dest.(type) {
	case map[string]any:
		return given, true
	case *map[string]any:
		return *given, true
	}
	v := reflect.ValueOf(dest)
	if v.Kind() == reflect.Struct { // db.Model(&row).Updates(page.Site{…})
		own := reflect.New(v.Type())
		own.Elem().Set(v)
		return own.Interface(), false
	}
	return dest, false
}

func (r Rows[T]) delete(stmt *gorm.Statement, db *gorm.DB, end *End) (int64, error) {
	about, err := About(stmt)
	if err != nil {
		return 0, err
	}
	rows, err := r.locked(stmt, about(db))
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if err := r.Remove(db, end, row); err != nil {
			return 0, err
		}
	}
	return int64(len(rows)), nil
}

func byKey(model *schema.Schema) clause.OrderByColumn {
	return clause.OrderByColumn{Column: clause.Column{Name: model.PrioritizedPrimaryField.DBName}}
}

// locked reads the rows of a statement so that nobody else changes them meanwhile, or that would get lost.
func (r Rows[T]) locked(stmt *gorm.Statement, q *gorm.DB) ([]T, error) {
	if q = q.Order(byKey(stmt.Schema)); q.Dialector.Name() == "postgres" {
		q = q.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})
	}
	return r.find(stmt, q)
}

func (r Rows[T]) find(stmt *gorm.Statement, q *gorm.DB) (rows []T, err error) {
	list := reflect.New(reflect.SliceOf(reflect.PointerTo(stmt.Schema.ModelType)))
	if err := q.Find(list.Interface()).Error; err != nil {
		return nil, err
	}
	for i := range list.Elem().Len() {
		rows = append(rows, list.Elem().Index(i).Interface().(T))
	}
	return rows, nil
}
