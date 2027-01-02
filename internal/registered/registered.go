// Package registered hears of what code does with the snippets and the settings, so that it counts like a save in the admin: the signals come,
// and the search and the visitors see it at once. The same goes for images and documents that only get another title or the like: what has to
// do with their files is up to the package media.
//
// These tables belong to the project. Unlike in internal/instead, GORM does the statement itself, with everything that a project may use
// there, such as gorm.Expr. This is only about what comes before it and after it. With SkipHooks, as in UpdateColumn, no signals come.
package registered

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/instead"
	"gotail.org/internal/logs"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/together"
	"gotail.org/internal/txctx"
)

// Changed hears of rows that are stored or gone.
type Changed func(ctx context.Context, table string, ids []uint)

// listener is a plugin of GORM.
type listener struct {
	db      *gorm.DB // for what comes after a transaction
	changed atomic.Pointer[Changed]

	savesMu sync.Mutex
	saves   map[any]save // by the pointer to the row
}

// batch has the rows of one table that a transaction has changed. The search reads all of them at once, and not each by itself.
type batch struct {
	ids    []uint
	isTold bool
}

// save is one whose row was not there. GORM begins with an UPDATE then, and goes on with a Create that has SkipHooks and the same pointer.
type save struct {
	isQuiet, isAsked bool
	at               time.Time
}

func (l *listener) remember(row any, s save) {
	l.savesMu.Lock()
	defer l.savesMu.Unlock()
	for other, old := range l.saves { // an Updates with Select("*") has no second part
		if s.at.Sub(old.at) > time.Minute {
			delete(l.saves, other)
		}
	}
	l.saves[row] = s
}

func (l *listener) recall(row any) (s save, ok bool) {
	l.savesMu.Lock()
	defer l.savesMu.Unlock()
	s, ok = l.saves[row]
	delete(l.saves, row)
	return s, ok
}

// Use tells changed what db and all handles that come from it do with the registered tables. db is used for reading, too.
func Use(db *gorm.DB, changed Changed) error {
	l, ok := db.Plugins[(*listener)(nil).Name()].(*listener)
	if !ok {
		l = &listener{db: db, saves: map[any]save{}}
		if err := db.Use(l); err != nil {
			return err
		}
	}
	l.changed.Store(&changed)
	return nil
}

const isAsked = "gotail:asked"

// Asked is a handle for a row that the project has seen already, as in the admin: BeforeSave does not come again.
func Asked(db *gorm.DB) *gorm.DB { return db.Set(isAsked, true).Session(&gorm.Session{}) }

func (*listener) Name() string { return "gotail:registered" }

func (l *listener) Initialize(db *gorm.DB) error {
	on, name := db.Callback(), l.Name()
	return errors.Join( // before all others, because nothing is locked yet: a signal may save something itself
		on.Create().Before("*").Register(name+":before", l.before(creating)),
		on.Update().Before("*").Register(name+":before", l.before(updating)),
		on.Delete().Before("*").Register(name+":before", l.before(deleting)),
		on.Update().After("gorm:update").Register(name+":given", storeGiven),
		on.Create().After("*").Register(name, l.after),
		on.Update().After("*").Register(name, l.after),
		on.Delete().After("*").Register(name, l.after),
	)
}

// work is a statement on a registered table.
type work struct {
	stmt     *gorm.Statement
	model    *schema.Schema // of the registered type
	of       *schema.Schema // of the statement, which may be about another struct for the same table
	rows     reflect.Value  // what the project has in hand
	isCreate bool
	isDelete bool
	isFile   bool // an image or a document
	isTold   bool // the search and the site have heard of it
	isQuiet  bool
	isAsked  bool          // the project has seen every row
	isPlain  bool          // a Create stores all of the structs, and they know their IDs afterwards
	isThere  map[uint]bool // the rows of a Create that were there before, and stay as they are
	begun    time.Time
	ids      []uint
	inHand   []any // the rows of the project, when these have everything that was stored
	gone     []any // those that were deleted

	given map[uint][]string // the columns that BeforeSave has changed, by the ID of a row in asked
	asked []any
}

const noted = "gotail:registered"

const (
	creating = iota
	updating
	deleting
)

func (l *listener) before(what int) func(db *gorm.DB) {
	return func(db *gorm.DB) {
		stmt := db.Statement
		if db.Error != nil || db.DryRun || stmt.SQL.Len() > 0 || instead.IsGoTails(db) {
			return
		}
		instead.Plain(stmt)
		blank, isFile := newRow(stmt.Table)
		if blank == nil || isFile && (stmt.Schema == nil || what == deleting || !media.IsPlain(stmt, what == creating)) {
			return
		}
		model, err := instead.SchemaOf(db, blank)
		w := &work{stmt: stmt, model: model, of: cmp.Or(stmt.Schema, model), rows: stmt.ReflectValue, isQuiet: stmt.SkipHooks, isFile: isFile}
		if err == nil && what == creating && w.isSecondPart() && reflect.ValueOf(stmt.Dest).Kind() == reflect.Pointer {
			if first, ok := l.recall(stmt.Dest); ok {
				w.isQuiet, w.isAsked = first.isQuiet, first.isAsked
			}
		}
		if err == nil {
			err = map[int]func(w *work) error{creating: create, updating: update, deleting: remove}[what](w)
		}
		if db.AddError(err) == nil {
			w.begun = time.Now()
			db.InstanceSet(noted, w)
		}
	}
}

// newRow is an empty row of a registered table, or nil for any other.
func newRow(table string) (row any, isFile bool) {
	if reg, ok := snippet.LookupSnippet(table); ok {
		return reg.New(), false
	}
	if reg, ok := setting.LookupSetting(table); ok {
		return reg.New(), false
	}
	switch table {
	case media.ImageTable():
		return media.NewImage(), true
	case media.DocumentTable():
		return media.NewDocument(), true
	}
	return nil, false
}

func (w *work) wants(signal hooks.HookType) bool {
	if w.isQuiet {
		return false
	}
	if signal == hooks.HookBeforeSave {
		if asked, _ := w.stmt.DB.Get(isAsked); asked == true || w.isAsked {
			return false
		}
	}
	return hooks.Hears(signal, reflect.New(w.model.ModelType).Interface())
}

func (w *work) ask(row any) error {
	return hooks.Fire(inTransaction(w.stmt), hooks.HookBeforeSave, row)
}

// inTransaction is the context for signals in the middle of a transaction whose end nobody notices.
func inTransaction(stmt *gorm.Statement) context.Context {
	pool := instead.Behind(stmt.ConnPool)
	if _, inTx := pool.(gorm.TxCommitter); inTx && !cleancommit.Knows(pool) {
		return txctx.With(stmt.Context, instead.Handle(stmt))
	}
	return stmt.Context
}

func (w *work) idOf(model *schema.Schema, row reflect.Value) uint {
	v := reflect.Indirect(model.PrioritizedPrimaryField.ReflectValueOf(w.stmt.Context, row))
	if !v.IsValid() || !v.CanConvert(reflect.TypeFor[uint]()) {
		return 0
	}
	return uint(v.Convert(reflect.TypeFor[uint]()).Uint())
}

// isOurs reports whether a struct is of the registered type, and not another view of the same table.
func (w *work) isOurs(row reflect.Value) bool {
	return row.Kind() == reflect.Struct && row.CanAddr() && row.Type() == w.model.ModelType
}

func (w *work) conflict() clause.OnConflict {
	conflict, _ := w.stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	return conflict
}

// isSecondPart is for the Create of a Save whose row was not there.
func (w *work) isSecondPart() bool {
	conflict := w.conflict()
	return w.isQuiet && conflict.UpdateAll && len(conflict.Columns) == 0
}

func create(w *work) error {
	w.isCreate = true
	conflict := w.conflict()
	omits := slices.DeleteFunc(slices.Clone(w.stmt.Omits), func(name string) bool { return name == clause.Associations })
	isWhole := len(omits) == 0 && (len(w.stmt.Selects) == 0 || slices.Equal(w.stmt.Selects, []string{"*"}))
	w.isPlain = isWhole && !conflict.DoNothing && len(conflict.DoUpdates) == 0
	asks := w.wants(hooks.HookBeforeSave)
	if !asks && !(conflict.DoNothing && w.wants(hooks.HookAfterSave)) {
		return nil
	}
	there, err := w.there(conflict)
	if err != nil {
		return err
	}
	w.isThere = map[uint]bool{}
	for v := range instead.RowsIn(w.rows) {
		stored := there[w.valuesOf(v, conflict)]
		if stored != nil && conflict.DoNothing {
			w.isThere[w.idOf(w.model, reflect.ValueOf(stored).Elem())] = true
			continue
		}
		if !asks {
			continue
		}
		if stored != nil && len(conflict.DoUpdates) > 0 {
			err = w.askForSome(v, reflect.ValueOf(stored).Elem(), conflict.DoUpdates)
		} else {
			err = w.askFor(v)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// there finds the rows that a Create may be in conflict with, by what they have in the columns of that.
func (w *work) there(conflict clause.OnConflict) (map[string]any, error) {
	if !conflict.DoNothing && len(conflict.DoUpdates) == 0 {
		return nil, nil
	}
	var all []clause.Expression
	for v := range instead.RowsIn(w.rows) {
		var same []clause.Expression
		for _, name := range w.keys(conflict) {
			value, isZero := w.valueOf(v, name)
			if isZero && name == w.key().Name {
				same = nil
				break
			}
			same = append(same, clause.Eq{Column: name, Value: value})
		}
		if len(same) > 0 {
			all = append(all, clause.And(same...))
		}
	}
	found := map[string]any{}
	for some := range slices.Chunk(all, atOnce) {
		rows, err := w.find(instead.Handle(w.stmt).Unscoped().Where(clause.Or(some...)))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			found[w.valuesOf(reflect.ValueOf(row).Elem(), conflict)] = row
		}
	}
	return found, nil
}

func (w *work) keys(conflict clause.OnConflict) (names []string) {
	for _, c := range conflict.Columns {
		if f := w.model.LookUpField(c.Name); f != nil {
			names = append(names, f.DBName)
		}
	}
	if len(names) == 0 {
		names = []string{w.key().Name}
	}
	return names
}

func (w *work) valuesOf(v reflect.Value, conflict clause.OnConflict) string {
	var all []any
	for _, name := range w.keys(conflict) {
		value, _ := w.valueOf(v, name)
		if stored, err := driver.DefaultParameterConverter.ConvertValue(value); err == nil {
			value = stored
		}
		all = append(all, value)
	}
	return fmt.Sprintf("%q", fmt.Sprint(all...))
}

// valueOf is what a row of the project, or a stored one, has for a column.
func (w *work) valueOf(v reflect.Value, column string) (value any, isZero bool) {
	if values, isMap := v.Interface().(map[string]any); isMap {
		for name, value := range values {
			if f := w.model.LookUpField(name); f != nil && f.DBName == column {
				return value, value == nil || reflect.ValueOf(value).IsZero()
			}
		}
		return nil, true
	}
	of := w.of
	if v.Kind() == reflect.Struct && v.Type() == w.model.ModelType {
		of = w.model
	}
	if f := of.LookUpField(column); f != nil && v.Kind() == reflect.Struct {
		return f.ValueOf(w.stmt.Context, v)
	}
	return nil, true
}

// askForSome is for a row that is there and gets only some of its columns from v, as when GORM puts it into the list of another one.
func (w *work) askForSome(v, stored reflect.Value, updates clause.Set) error {
	ctx := w.stmt.Context
	var columns []string
	for _, a := range updates {
		from, isTaken := a.Value.(clause.Column) // "excluded" is what the Create has
		if f := w.model.LookUpField(a.Column.Name); f != nil && isTaken && from.Table == "excluded" {
			if value, _ := w.valueOf(v, f.DBName); f.Set(ctx, stored, value) == nil {
				columns = append(columns, f.DBName)
			}
		}
	}
	changed, err := w.look(stored)
	if err != nil {
		return err
	}
	changed = slices.DeleteFunc(changed, func(column string) bool { return !slices.Contains(columns, column) })
	return w.giveTo(v, stored, changed)
}

// askFor lets the project see a new row, which may also be a map or another struct for the same table.
func (w *work) askFor(v reflect.Value) error {
	if w.isOurs(v) {
		return w.ask(v.Addr().Interface())
	}
	ctx, row := w.stmt.Context, reflect.New(w.model.ModelType)
	if _, isMap := v.Interface().(map[string]any); !isMap && v.Kind() != reflect.Struct {
		return nil
	}
	for _, f := range w.model.Fields {
		if f.DBName == "" {
			continue
		}
		if value, _ := w.valueOf(v, f.DBName); value != nil && !isCalculated(value) {
			if err := f.Set(ctx, row.Elem(), value); err != nil {
				return err
			}
		}
	}
	changed, err := w.look(row.Elem())
	if err != nil {
		return err
	}
	return w.giveTo(v, row.Elem(), changed)
}

// giveTo puts what a signal has changed in row into what the project is going to store.
func (w *work) giveTo(v, row reflect.Value, changed []string) error {
	values, isMap := v.Interface().(map[string]any)
	for _, column := range changed {
		value, _ := w.model.LookUpField(column).ValueOf(w.stmt.Context, row)
		if isMap {
			for name := range values {
				if f := w.model.LookUpField(name); f != nil && f.DBName == column {
					delete(values, name)
				}
			}
			values[column] = value
		} else if f := w.of.LookUpField(column); f != nil {
			if err := f.Set(w.stmt.Context, v, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// look lets the project see a row of its type, and returns the columns that it has changed in it.
func (w *work) look(row reflect.Value) (changed []string, err error) {
	ask := func() error { return w.ask(row.Addr().Interface()) }
	if !together.CanCopy(row.Type()) { // what it changes would not be noticed
		return nil, ask()
	}
	seen := instead.Seen{}
	if _, err := seen.Look(w.stmt.Context, w.model, row, ask); err != nil {
		return nil, err
	}
	for _, columns := range seen {
		for column := range columns {
			changed = append(changed, column)
		}
	}
	return changed, nil
}

func isCalculated(value any) bool {
	switch value.(type) {
	case clause.Expression, *gorm.DB:
		return true
	}
	list, _ := value.([]any) // how GORM passes on a query
	return len(list) == 1 && isCalculated(list[0])
}

func update(w *work) error {
	stmt := w.stmt
	if stmt.Schema != nil && (!w.rows.CanAddr() || stmt.Model != stmt.Dest) { // as GORM does it later
		for w.rows = reflect.ValueOf(stmt.Model); w.rows.Kind() == reflect.Pointer; w.rows = w.rows.Elem() {
		}
	}
	isSave := reflect.TypeOf(stmt.Dest).Kind() == reflect.Pointer && stmt.Dest == stmt.Model && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0
	if isSave && w.isOurs(w.rows) {
		row := w.rows.Addr().Interface()
		w.ids, w.inHand = w.held(), []any{row}
		if w.wants(hooks.HookBeforeSave) {
			w.isAsked = true
			return w.ask(row)
		}
		return nil
	}
	w.ids = w.held()
	if !w.wants(hooks.HookBeforeSave) {
		return w.name()
	}
	rows, err := w.read()
	if err != nil {
		return err
	}
	set := w.assignments()
	w.ids, w.given = nil, map[uint][]string{}
	for _, row := range rows {
		v := reflect.ValueOf(row).Elem()
		for _, a := range set {
			if f := w.model.LookUpField(a.Column.Name); f != nil && !isCalculated(a.Value) {
				if err := f.Set(stmt.Context, v, a.Value); err != nil {
					return err
				}
			}
		}
		changed, err := w.look(v)
		if err != nil {
			return err
		}
		id := w.idOf(w.model, v)
		if w.ids = append(w.ids, id); len(changed) > 0 {
			w.given[id], w.asked = changed, append(w.asked, row)
		}
	}
	return nil
}

// assignments is what an Update writes. GORM also puts that into the struct of the project, which is too early here, so it gets another one.
func (w *work) assignments() clause.Set {
	blank := reflect.New(w.of.ModelType)
	return callbacks.ConvertToAssignments(&gorm.Statement{
		DB: w.stmt.DB, Context: w.stmt.Context, Schema: w.of, Table: w.stmt.Table, Clauses: map[string]clause.Clause{},
		Model: blank.Interface(), ReflectValue: blank.Elem(), Dest: w.stmt.Dest, Selects: w.stmt.Selects, Omits: w.stmt.Omits, SkipHooks: w.stmt.SkipHooks,
	})
}

// storeGiven stores what BeforeSave has changed in the rows of an Update, after that and in the same transaction.
func storeGiven(db *gorm.DB) {
	w := workOf(db)
	if w == nil || db.Error != nil || db.RowsAffected == 0 {
		return
	}
	for _, row := range w.asked {
		v := reflect.ValueOf(row).Elem()
		id := w.idOf(w.model, v)
		if db.AddError(instead.Own(instead.Handle(w.stmt)).Unscoped().Model(row).Select(w.given[id]).UpdateColumns(row).Error) != nil {
			return
		}
		for held := range instead.RowsIn(w.rows) {
			if held.Kind() != reflect.Struct || !held.CanAddr() || w.idOf(w.of, held) != id {
				continue
			}
			for _, column := range w.given[id] {
				if f := w.of.LookUpField(column); f != nil {
					value, _ := w.model.LookUpField(column).ValueOf(w.stmt.Context, v)
					_ = db.AddError(f.Set(w.stmt.Context, held, value))
				}
			}
		}
	}
}

func remove(w *work) error {
	w.isDelete = true
	if !w.wants(hooks.HookAfterDelete) {
		w.ids = w.held()
		return w.name()
	}
	var err error
	w.gone, err = w.read()
	for _, row := range w.gone {
		w.ids = append(w.ids, w.idOf(w.model, reflect.ValueOf(row).Elem()))
	}
	w.gone = slices.DeleteFunc(w.gone, func(row any) bool { // somebody has heard of that when it went to the trash bin
		for _, f := range w.model.Fields {
			if at, ok := f.ReflectValueOf(w.stmt.Context, reflect.ValueOf(row).Elem()).Interface().(gorm.DeletedAt); ok && f.DBName != "" && at.Valid {
				return true
			}
		}
		return false
	})
	return err
}

// held are the IDs of db.Save(&author), db.Model(&author) or db.Delete(&authors).
func (w *work) held() (ids []uint) {
	if k := w.rows.Kind(); k != reflect.Struct && k != reflect.Slice && k != reflect.Array {
		return nil
	}
	for v := range instead.RowsIn(w.rows) {
		if v.Kind() != reflect.Struct {
			return nil
		}
		id := w.idOf(w.of, v)
		if id == 0 {
			return nil // its conditions say which rows it is about
		}
		ids = append(ids, id)
	}
	return ids
}

// name finds the IDs of the rows when the conditions say which ones these are.
func (w *work) name() error {
	if len(w.ids) > 0 {
		return nil
	}
	rows, err := w.about()
	if rows == nil || err != nil {
		return err
	}
	key := w.stmt.Quote(clause.Column{Table: w.stmt.Table, Name: w.key().Name})
	if err := rows.Distinct(key).Order(key).Scan(&w.ids).Error; err != nil { // the statement itself may still work
		logs.Default().Warn("gotail: the search and the signals do not hear of a change", "table", w.stmt.Table, "error", err)
		w.ids = nil
	}
	return nil
}

func (w *work) key() clause.Column {
	return clause.Column{Name: w.model.PrioritizedPrimaryField.DBName}
}

// about are the rows of an Update or a Delete, or nil when GORM is going to refuse it.
func (w *work) about() (*gorm.DB, error) {
	about, err := instead.About(&gorm.Statement{
		DB: w.stmt.DB, Context: w.stmt.Context, Schema: w.of, Clauses: cloned(w.stmt.Clauses),
		Model: w.stmt.Model, Dest: w.stmt.Dest, ReflectValue: w.rows,
	})
	if errors.Is(err, gorm.ErrMissingWhereClause) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows := about(instead.Handle(w.stmt)).Table(w.stmt.Table)
	if w.stmt.Unscoped {
		rows = rows.Unscoped()
	}
	if from, ok := w.stmt.Clauses["FROM"].Expression.(clause.From); ok && len(from.Tables) > 0 { // UPDATE ... FROM
		rows = rows.Clauses(clause.From{Tables: append([]clause.Table{{Name: w.stmt.Table}}, from.Tables...)}).Distinct(w.stmt.Quote(w.stmt.Table) + ".*")
	}
	return rows, nil
}

func cloned(clauses map[string]clause.Clause) map[string]clause.Clause {
	own := make(map[string]clause.Clause, len(clauses))
	for name, c := range clauses {
		own[name] = c
	}
	return own
}

// read returns pointers to the rows of an Update or a Delete, as they are stored now.
func (w *work) read() ([]any, error) {
	rows, err := w.about()
	if rows == nil || err != nil {
		return nil, err
	}
	return w.find(rows.Order(w.stmt.Quote(clause.Column{Table: w.stmt.Table, Name: w.key().Name})))
}

func (w *work) find(rows *gorm.DB) (found []any, err error) {
	list := reflect.New(reflect.SliceOf(reflect.PointerTo(w.model.ModelType)))
	if err := rows.Find(list.Interface()).Error; err != nil {
		return nil, err
	}
	for i := range list.Elem().Len() {
		found = append(found, list.Elem().Index(i).Interface())
	}
	return found, nil
}

func workOf(db *gorm.DB) *work {
	w, _ := db.InstanceGet(noted)
	found, _ := w.(*work)
	return found
}

// after comes when a statement is over, with the transaction that GORM has begun for it.
func (l *listener) after(db *gorm.DB) {
	w, stmt := workOf(db), db.Statement
	if w == nil || db.Error != nil {
		return
	}
	if db.RowsAffected == 0 {
		if row := reflect.ValueOf(stmt.Dest); !w.isCreate && !w.isDelete && row.Kind() == reflect.Pointer && stmt.Dest == stmt.Model {
			l.remember(stmt.Dest, save{w.isQuiet, w.isAsked, time.Now()})
		}
		return
	}
	if w.isCreate {
		w.noteNew()
	}
	if deleted, ok := stmt.Clauses["SET"].Expression.(clause.Set); ok && w.isDelete { // it only went to the trash bin
		for _, row := range w.gone {
			for _, a := range deleted {
				if f := w.model.LookUpField(a.Column.Name); f != nil {
					_ = f.Set(stmt.Context, reflect.ValueOf(row).Elem(), a.Value)
				}
			}
		}
	}
	pool := instead.Behind(stmt.ConnPool)
	_, inTx := pool.(gorm.TxCommitter)
	switch {
	case cleancommit.Knows(pool):
		ctx := context.WithoutCancel(stmt.Context)
		w.inHand = nil // the project goes on with them
		// The first statement that is stored tells of the rows of all. To look at one again that was taken back does no harm.
		all := cleancommit.Shared(pool, noted+stmt.Table, func() any { return &batch{} }).(*batch)
		all.ids = append(all.ids, w.ids...)
		cleancommit.Later(pool, func() {
			db := l.db.WithContext(ctx)
			if w.isTold = true; !all.isTold && !w.isToldBySignal() {
				all.isTold = true
				(*l.changed.Load())(ctx, stmt.Table, slices.Compact(slices.Sorted(slices.Values(all.ids))))
			}
			l.tell(ctx, w, db)
		}, func() {})
	case inTx:
		l.tell(inTransaction(stmt), w, instead.Handle(stmt))
	default:
		took, start := time.Since(w.begun), time.Now()
		if _, isOnly := pool.(*sql.Conn); isOnly { // as in db.Connection: there may be no other one
			own := instead.Handle(stmt)
			l.tell(txctx.With(stmt.Context, own), w, own)
		} else {
			ctx, stop := hooks.Detached(stmt.Context)
			l.tell(ctx, w, l.db.WithContext(ctx))
			stop()
		}
		if time.Since(start) > 50*time.Millisecond {
			logNow(db, took)
		}
	}
}

// logNow writes the line of a statement into GORM's log. That would also count the time of the signals, and call it slow SQL.
func logNow(db *gorm.DB, took time.Duration) {
	stmt := db.Statement
	db.Logger.Trace(stmt.Context, time.Now().Add(-took), func() (string, int64) {
		query, vars := stmt.SQL.String(), stmt.Vars
		if filter, ok := db.Logger.(gorm.ParamsFilter); ok {
			query, vars = filter.ParamsFilter(stmt.Context, query, vars...)
		}
		return db.Dialector.Explain(query, vars...), db.RowsAffected
	}, db.Error)
	stmt.SQL.Reset()
}

// newID is the ID of a row of a Create, as soon as GORM has done that.
func (w *work) newID(v reflect.Value) (id uint) {
	if values, isMap := reflect.Indirect(v).Interface().(map[string]any); isMap {
		given := reflect.ValueOf(values[w.key().Name])
		if w.stmt.Schema == nil {
			given = reflect.ValueOf(values["@id"]) // where GORM puts it
		}
		if given.IsValid() && given.CanConvert(reflect.TypeFor[uint]()) {
			id = uint(given.Convert(reflect.TypeFor[uint]()).Uint())
		}
	} else if v.Kind() == reflect.Struct {
		id = w.idOf(w.of, v)
	}
	return id
}

// IDsOf says which rows of a registered table a statement has written, as soon as GORM has done that and before it ends its transaction.
func IDsOf(db *gorm.DB) (ids []uint) {
	w := workOf(db)
	if w == nil || !w.isCreate {
		if w != nil {
			ids = w.ids
		}
		return ids
	}
	for v := range instead.RowsIn(w.rows) {
		if id := w.newID(v); id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// noteNew finds the IDs of a Create.
func (w *work) noteNew() {
	w.ids = nil
	areOurs := true
	for v := range instead.RowsIn(w.rows) {
		id := w.newID(v)
		if id == 0 || w.isThere[id] {
			continue // it was there already, and GORM has passed over it
		}
		w.ids = append(w.ids, id)
		if areOurs = areOurs && w.isOurs(v); areOurs {
			w.inHand = append(w.inHand, v.Addr().Interface())
		}
	}
	if !areOurs || !w.isPlain { // the database may have something else than these structs
		w.inHand = nil
	}
}

const atOnce = 200

// signal is the one that comes when the change is stored.
func (w *work) signal() hooks.HookType {
	if w.isDelete {
		return hooks.HookAfterDelete
	}
	return hooks.HookAfterSave
}

// isToldBySignal is for images and documents: package search has handlers for their signals.
func (w *work) isToldBySignal() bool { return w.isFile && w.wants(w.signal()) }

// tell comes when the change is stored. db sees it.
func (l *listener) tell(ctx context.Context, w *work, db *gorm.DB) {
	if !w.isTold && !w.isToldBySignal() {
		(*l.changed.Load())(ctx, w.stmt.Table, w.ids)
	}
	signal := w.signal()
	if !w.wants(signal) {
		return
	}
	ctx = hooks.Many(ctx)
	fire := func(rows []any) {
		if w.isFile {
			ctx = inStep(ctx, rows)
		}
		for _, row := range rows {
			_ = hooks.Fire(ctx, signal, row)
		}
	}
	if w.isDelete {
		fire(w.gone)
		return
	}
	if w.inHand != nil {
		fire(w.inHand)
		return
	}
	for some := range slices.Chunk(w.ids, atOnce) {
		rows, err := w.find(db.Unscoped().Where(clause.IN{Column: w.key(), Values: anys(some)}).Order(clause.OrderByColumn{Column: w.key()}))
		if err != nil {
			logs.Default().Error("gotail: reading what was saved, for its signal", "table", w.stmt.Table, "error", err)
			return
		}
		fire(rows)
	}
}

func anys(ids []uint) (all []any) {
	for _, id := range ids {
		all = append(all, id)
	}
	return all
}

// inStep lets the search read all files of a statement at the first one.
func inStep(ctx context.Context, rows []any) context.Context {
	var images []*media.Image
	var documents []*media.Document
	for _, row := range rows {
		if i, ok := row.(media.ImageModel); ok {
			images = append(images, i.Base())
		} else if d, ok := row.(media.DocumentModel); ok {
			documents = append(documents, d.Base())
		}
	}
	if len(images) > 0 {
		return sectionctx.With(ctx, images)
	}
	return sectionctx.With(ctx, documents)
}
