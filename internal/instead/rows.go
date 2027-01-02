package instead

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/cleancommit"
	"gotail.org/internal/refusal"
)

// Rows does what a statement of GORM wants with a table of GoTail's own, one row at a time and with the checks that belong to it. The type of
// a field in the model gives its clauses to GORM. T is a pointer to the model, or what several of them have in common. Nothing is stored
// when one of the rows is refused. Only Add, Change and Remove have to be there, for the clauses that are used.
type Rows[T any] struct {
	// Table is for a T that other tables may have as well.
	Table func() string
	// Before gets a statement ready while nothing is locked yet, see cleancommit.Early. isAsked says that the project has seen its rows.
	Before func(stmt *gorm.Statement, isNew bool) (isAsked bool, err error)
	// Ask lets the project see a row of an Update that Before could not know. It may be nil.
	Ask func(db *gorm.DB, end *End, row T) error
	// In runs fn in the transaction of a statement. It is for a table where one row depends on others.
	In     func(db *gorm.DB, fn func(tx *gorm.DB) error) error
	Add    func(db *gorm.DB, end *End, row T) error
	Change func(db *gorm.DB, end *End, row, before T) error
	Remove func(db *gorm.DB, end *End, row T) error
	// Besides gives row what an Update has for Field, which has no column: dest is the map or a pointer to the struct that it got. With
	// isAll, which is a Save, what is empty there is meant to be. isGiven says that the Update has something for it.
	Besides func(dest any, isAll bool, row T) (isGiven bool, err error)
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

func (c rowClause[T]) isAbout(stmt *gorm.Statement) bool {
	if IsOwn(stmt.DB) || stmt.DB.Error != nil || stmt.DB.DryRun || stmt.SQL.Len() > 0 || stmt.Table != stmt.Schema.Table || c.Table != nil && stmt.Table != c.Table() {
		return false
	}
	_, isOurs := reflect.New(stmt.Schema.ModelType).Interface().(T)
	return isOurs
}

// asked is what the project has seen before the statement has its turn.
type asked struct {
	isAll bool // every row that there is
	seen  Seen
}

// Early lets the project see the rows, see cleancommit.Early.
func (c rowClause[T]) Early(stmt *gorm.Statement) (found any, undo func(), err error) {
	if c.what == deleting || !c.isAbout(stmt) {
		return nil, nil, nil
	}
	Plain(stmt)
	giveBack, e := remember(stmt), asked{}
	if c.Before != nil {
		e.isAll, err = c.Before(stmt, c.what == creating)
	}
	if err == nil && c.what == updating && c.Ask != nil && !e.isAll {
		e.seen, err = c.look(stmt)
	}
	if err != nil {
		giveBack()
		return nil, nil, err
	}
	return e, giveBack, nil
}

func (c rowClause[T]) ModifyStatement(stmt *gorm.Statement) {
	if !c.isAbout(stmt) {
		return
	}
	found, giveBack, err := cleancommit.Found(stmt, c)
	e, _ := found.(asked)
	if giveBack == nil {
		giveBack = remember(stmt)
	}
	Do(stmt, func(db *gorm.DB, end *End) (n int64, _ error) {
		end.IsAsked = e.isAll
		in := c.In
		if in == nil {
			in = func(db *gorm.DB, fn func(tx *gorm.DB) error) error { return Writing(db, stmt.Schema, fn) }
		}
		var change *updateOf[T]
		if err == nil && c.what == updating {
			if change, err = c.begin(stmt); err == nil {
				change.seen = e.seen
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

// IsSecondPart is for the Create of a Save whose row was not there. The project has seen that before the Update.
func IsSecondPart(stmt *gorm.Statement) bool {
	conflict := conflictOf(stmt)
	return stmt.SkipHooks && conflict.UpdateAll && len(conflict.Columns) == 0
}

func conflictOf(stmt *gorm.Statement) clause.OnConflict {
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	return conflict
}

// MayBeThere reports whether a row of a Create may be stored already and stay as it is, or get only some columns. GORM saves like that what
// another row refers to, such as the account that a story belongs to. The project sees such a row when it is clear what happens to it.
func MayBeThere(stmt *gorm.Statement, row reflect.Value) bool {
	conflict := conflictOf(stmt)
	_, isNew := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, row)
	return !isNew && (conflict.DoNothing || len(conflict.DoUpdates) > 0)
}

// stored finds the row that a Create with ON CONFLICT is about. It may be nil.
func (r Rows[T]) stored(stmt *gorm.Statement, db *gorm.DB, row reflect.Value) (found []T, err error) {
	conflict, key := conflictOf(stmt), stmt.Schema.PrioritizedPrimaryField
	id, isNew := key.ValueOf(stmt.Context, row)
	if isNew || !conflict.DoNothing && !conflict.UpdateAll && len(conflict.DoUpdates) == 0 {
		return nil, nil
	}
	return r.locked(stmt, db.Where(clause.Eq{Column: key.DBName, Value: id}))
}

func (r Rows[T]) create(stmt *gorm.Statement, db *gorm.DB, end *End) (n int64, err error) {
	conflict, model, ctx := conflictOf(stmt), stmt.Schema, stmt.Context
	key := model.PrioritizedPrimaryField
	isOther := func(c clause.Column) bool { return model.LookUpField(c.Name) != key }
	if (conflict.UpdateAll || len(conflict.DoUpdates) > 0) && (slices.ContainsFunc(conflict.Columns, isOther) || conflict.OnConstraint != "" || len(conflict.Where.Exprs) > 0) {
		return 0, fmt.Errorf("gotail: a Create cannot change the %s that it is in conflict with: read that, change it and save it", model.Name)
	}
	var ids []uint
	isAsked := end.IsAsked
	for v := range RowsOf(stmt) {
		if v.Kind() != reflect.Struct || !v.CanAddr() {
			return 0, fmt.Errorf("gotail: Create needs a pointer to a %s, or a list of them", model.Name)
		}
		end.IsAsked = isAsked && !MayBeThere(stmt, v)
		before := reflect.New(v.Type()).Elem()
		before.Set(v)
		stored, err := r.stored(stmt, db, v)
		if err != nil {
			return 0, err
		}
		isThere := len(stored) > 0
		switch {
		case isThere && conflict.DoNothing:
		case isThere && len(conflict.DoUpdates) > 0:
			if err := r.changeSome(stmt, db, end, v, stored[0]); err != nil {
				return 0, err
			}
			n++
		default:
			own, giveBack := end.Keep(model, v)
			row := own.Addr().Interface().(T)
			if isThere {
				was := reflect.ValueOf(stored[0]).Elem()
				for _, f := range model.Fields { // as GORM does it
					_, isZero := f.ValueOf(ctx, own)
					switch {
					case f.DBName == "":
					case f.AutoUpdateTime > 0:
						err = f.Set(ctx, own, stmt.DB.NowFunc())
					case f.AutoCreateTime > 0 && isZero:
						f.ReflectValueOf(ctx, own).Set(f.ReflectValueOf(ctx, was))
					}
					if err != nil {
						return 0, err
					}
				}
				err = r.Change(db, end, row, stored[0])
			} else {
				err = r.Add(db, end, row)
			}
			var refused *refusal.Error
			if conflict.DoNothing && errors.As(err, &refused) && refused.Taken {
				v.Set(before)
			} else if err != nil {
				return 0, err
			} else {
				giveBack()
				n++
			}
		}
		if id, _ := key.ValueOf(ctx, v); key.FieldType.Kind() == reflect.Uint {
			ids = append(ids, id.(uint))
		}
	}
	ReturnIDs(stmt, ids)
	return n, nil
}

// changeSome is for a row that is there and gets only some columns: GORM puts accounts like that into the list of a team, say.
func (r Rows[T]) changeSome(stmt *gorm.Statement, db *gorm.DB, end *End, v reflect.Value, before T) error {
	model, ctx := stmt.Schema, stmt.Context
	into, was := reflect.New(model.ModelType), reflect.ValueOf(before).Elem()
	into.Elem().Set(was)
	Separate(model, into.Elem())
	id, _ := model.PrioritizedPrimaryField.ValueOf(ctx, was)
	isSame := true
	for _, a := range conflictOf(stmt).DoUpdates {
		f := model.LookUpField(a.Column.Name)
		if f == nil || f.DBName == "" {
			return fmt.Errorf("gotail: %s has no field %q", model.Name, a.Column.Name)
		}
		value := a.Value
		if from, isColumn := value.(clause.Column); isColumn && from.Table == "excluded" { // what the Create has
			given := model.LookUpField(from.Name)
			if given == nil {
				return fmt.Errorf("gotail: %s has no field %q", model.Name, from.Name)
			}
			value, _ = given.ValueOf(ctx, v)
		}
		if err := set(stmt, db, f, into.Elem(), id, value); err != nil {
			return err
		}
		isSame = isSame && (f.AutoUpdateTime > 0 || Same(f.ReflectValueOf(ctx, was).Interface(), f.ReflectValueOf(ctx, into.Elem()).Interface()))
	}
	if !isSame {
		if err := r.Change(db, end, into.Interface().(T), before); err != nil {
			return err
		}
	}
	return nil
}

// set gives a field of row, which has this id, a value. The database may have to calculate it first, as for gorm.Expr("visits + 1").
func set(stmt *gorm.Statement, db *gorm.DB, f *schema.Field, row reflect.Value, id, value any) error {
	isCalculated := false
	switch given := value.(type) {
	case clause.Expression:
		isCalculated = true
	case *gorm.DB:
		value, isCalculated = []any{given}, true // GORM puts a list into brackets, and passes on a query like that itself
	case []any:
		if len(given) == 1 {
			_, isCalculated = given[0].(*gorm.DB)
		}
	}
	if !isCalculated {
		return f.Set(stmt.Context, row, value)
	}
	into := reflect.New(stmt.Schema.ModelType)
	found := db.Session(&gorm.Session{SkipHooks: true}).Unscoped().Model(into.Interface()).
		Select("? AS ?", value, clause.Column{Name: f.DBName}).
		Where(clause.Eq{Column: stmt.Schema.PrioritizedPrimaryField.DBName, Value: id})
	if f.IndirectFieldType == reflect.TypeFor[time.Time]() { // SQLite gives back a text, because what it has calculated has no type
		var at any
		if err := found.Row().Scan(&at); err != nil {
			return err
		}
		if text, isText := at.(string); isText {
			var err error
			if at, err = timeOf(text); err != nil {
				return err
			}
		}
		return f.Set(stmt.Context, row, at)
	}
	if err := found.Take(into.Interface()).Error; err != nil {
		return err
	}
	f.ReflectValueOf(stmt.Context, row).Set(f.ReflectValueOf(stmt.Context, into.Elem()))
	return nil
}

// timeOf reads a time as SQLite writes it. Without a time zone it is in UTC.
func timeOf(text string) (at time.Time, err error) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04", time.DateOnly} {
		if at, err = time.Parse(layout, text); err == nil {
			return at, nil
		}
	}
	return at, fmt.Errorf("gotail: “%s” is no time", text)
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
	u := &updateOf[T]{stmt: stmt, about: about, held: map[any]reflect.Value{}}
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

// look lets the project see the rows of an Update while nothing is locked yet.
func (r Rows[T]) look(stmt *gorm.Statement) (Seen, error) {
	about, err := AboutEarly(stmt)
	if err != nil {
		return nil, nil // GORM says it when it is its turn
	}
	db, end := Handle(stmt), EndOf(stmt)
	u := &updateOf[T]{stmt: stmt, set: Assignments(stmt), seen: Seen{}}
	u.dest, u.isMap = valuesOf(stmt.Dest)
	rows, err := r.find(stmt, about(db).Order(byKey(stmt.Schema)))
	if err != nil {
		return nil, err
	}
	for _, before := range rows {
		row, _, err := r.changed(u, db, before)
		if err == nil {
			_, err = u.seen.Look(stmt.Context, stmt.Schema, reflect.ValueOf(row).Elem(), func() error { return r.Ask(db, end, row) })
		}
		if err != nil {
			return nil, err
		}
	}
	return u.seen, nil
}

// changed is a row with everything that the statement has for it, in these fields.
func (r Rows[T]) changed(u *updateOf[T], db *gorm.DB, before T) (row T, fields []*schema.Field, err error) {
	into := reflect.New(u.stmt.Schema.ModelType)
	into.Elem().Set(reflect.ValueOf(before).Elem())
	Separate(u.stmt.Schema, into.Elem()) // GORM writes a new value behind a pointer that is there
	row = into.Interface().(T)
	id, _ := u.stmt.Schema.PrioritizedPrimaryField.ValueOf(u.stmt.Context, into.Elem())
	for _, a := range u.set {
		f := u.stmt.Schema.LookUpField(a.Column.Name)
		if f == nil || f.DBName == "" {
			if u.isMap && r.Besides != nil && strings.EqualFold(a.Column.Name, r.Field) {
				continue
			}
			return row, nil, fmt.Errorf("gotail: %s has no field %q", u.stmt.Schema.Name, a.Column.Name)
		}
		if err := set(u.stmt, db, f, into.Elem(), id, a.Value); err != nil {
			return row, nil, err
		}
		fields = append(fields, f)
	}
	if r.Besides == nil {
		return row, fields, nil
	}
	isGiven, err := r.Besides(u.dest, u.isSave, row)
	for _, f := range u.stmt.Schema.Fields {
		if isGiven && strings.EqualFold(f.Name, r.Field) {
			fields = append(fields, f)
		}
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
		row, fields, err := r.changed(u, db, before)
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
				if f.DBName != "" || r.Besides != nil && strings.EqualFold(f.Name, r.Field) {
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
