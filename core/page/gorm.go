package page

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// GORM asks the type of every field whether it takes part in a statement, as gorm.DeletedAt does. Path takes part for the whole page:
// it does itself what GORM would do, with everything that belongs to it, and leaves GORM only a statement without any effect. So all
// ways to change something with GORM work for pages, with any handle.

func (Path) QueryClauses(*schema.Field) []clause.Interface { return []clause.Interface{reads} }
func (Path) CreateClauses(f *schema.Field) []clause.Interface {
	giveColumns(f.Schema)
	return []clause.Interface{creates}
}
func (Path) UpdateClauses(*schema.Field) []clause.Interface { return []clause.Interface{updates} }
func (Path) DeleteClauses(*schema.Field) []clause.Interface { return []clause.Interface{deletes} }

type part int

const (
	reads part = iota
	creates
	updates
	deletes
)

func (part) Name() string               { return "" }
func (part) Build(clause.Builder)       {}
func (part) MergeClause(*clause.Clause) {}

func (of part) ModifyStatement(stmt *gorm.Statement) {
	db := stmt.DB
	contentType, ok := pageTypeOf(stmt.Schema)
	if !ok || stmt.Table != stmt.Schema.Table || db.Error != nil {
		return
	}
	usePlain(db, contentType, stmt.Schema.ModelType)
	if of == reads && db.Plugins[typeReader{}.Name()] == nil {
		typeReader{}.read(db)
	}
	if db.DryRun {
		return
	}
	state, isOther := stateOf(db)
	if of == reads {
		if isOther {
			_ = db.AddError(state.read(stmt))
		}
		return
	}
	if isOther && (!state.isNewest || of == deletes) {
		_ = db.AddError(errors.New("page: Revision() is for reading and saving a page, and Revision(7) only for reading it"))
		return
	}
	if _, ok := LookupPageType(contentType); !ok {
		_ = db.AddError(fmt.Errorf("page: %s is not registered: call app.RegisterPageType", contentType))
		return
	}
	stmt.SQL.WriteString(isDone)
	s, waiting := storeFor(stmt)
	n, err := s.do(of, stmt)
	if db.AddError(err) != nil {
		return
	}
	done := &answered{ConnPool: stmt.ConnPool, rows: n}
	if _, isOwn := db.InstanceGet("gorm:started_transaction"); isOwn {
		done.after = waiting.tell
	} else {
		waiting.tell() // in a transaction of the project, or without any
	}
	stmt.ConnPool = done
}

// storeFor is a store for one statement of the project, with the signals that wait for its end.
func storeFor(stmt *gorm.Statement) (*Store, *signals) {
	db := stmt.DB
	fresh := db.Session(&gorm.Session{NewDB: true}).Set("gotail:page", true) // Set forgets the table of stmt
	fresh = fresh.Session(&gorm.Session{Context: stmt.Context})
	fresh.DisableNestedTransaction = false // what fails in the middle has to leave no traces
	s := NewStore(fresh)
	s.waiting = &signals{}
	if own := defaultStore.Load(); own.isPlain {
		s.isPlain, s.hasTrash = true, true
	}
	of, _ := stateOf(db)
	if of.isNewest {
		s.inRevision, s.also = true, func(tx *gorm.DB, p PageInterface) error { return recordRevision(stmt.Context, tx, p) }
	}
	_, isOwn := db.InstanceGet("gorm:started_transaction")
	if _, inTx := stmt.ConnPool.(gorm.TxCommitter); inTx && !isOwn {
		s.waiting.in = fresh
	}
	return s, s.waiting
}

func (s *Store) do(of part, stmt *gorm.Statement) (int64, error) {
	switch of {
	case creates:
		return s.createRows(stmt)
	case updates:
		return s.updateRows(stmt)
	}
	return s.deleteRows(stmt)
}

// signals wait until what they tell of is stored.
type signals struct {
	all []func()
	in  *gorm.DB // the transaction of the project that a statement is a part of, or nil. Nobody knows when that ends.
}

func (w *signals) tell() {
	for _, tell := range w.all {
		tell()
	}
}

// after runs fn when the change is stored: now, or at the end of the statement of GORM that it is a part of.
func (s *Store) after(fn func()) {
	if s.waiting == nil {
		fn()
		return
	}
	s.waiting.all = append(s.waiting.all, fn)
}

const isDone = "/* done by GoTail */"

// answered is the connection for a statement that is done already.
type answered struct {
	gorm.ConnPool
	rows  int64
	after func()
}

func (a *answered) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if query == isDone {
		return driver.RowsAffected(a.rows), nil
	}
	return a.ConnPool.ExecContext(ctx, query, args...)
}

func (a *answered) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if query == isDone { // the IDs are in the pages already
		query, args = "SELECT 1 AS id WHERE 1 = 0", nil
	}
	return a.ConnPool.QueryContext(ctx, query, args...)
}

func (a *answered) Commit() error {
	err := a.ConnPool.(gorm.TxCommitter).Commit()
	if err == nil && a.after != nil {
		a.after()
	}
	return err
}

func (a *answered) Rollback() error { return a.ConnPool.(gorm.TxCommitter).Rollback() }

// createRows is for Create, and for Save with a list, in which some may be there already.
func (s *Store) createRows(stmt *gorm.Statement) (int64, error) {
	conflict, isUpsert := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if conflict.DoNothing && allStored(stmt) {
		return 0, nil // a page that another model refers to, which GORM wants to be there
	}
	var pages []PageInterface
	for row := range rowsOf(stmt) {
		if row.Kind() != reflect.Struct || !row.CanAddr() {
			return 0, fmt.Errorf("page: Create needs a pointer to a %s, or a list of them", stmt.Schema.Name)
		}
		pages = append(pages, row.Addr().Interface().(PageInterface))
	}
	before := make([]BasePage, len(pages))
	for i, p := range pages {
		before[i] = *p.GetBasePage()
	}
	err := s.inOne(stmt.Context, func(s *Store) error {
		if conflict.DoNothing {
			return s.addFree(stmt.Context, pages)
		}
		if isDone, err := s.addMany(stmt.Context, pages); isDone || err != nil {
			return err
		}
		if isUpsert {
			return s.saveList(stmt.Context, pages)
		}
		for _, p := range pages {
			if err := s.add(stmt.Context, p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		for i, p := range pages { // or the next try would look like a page that is there
			*p.GetBasePage() = before[i]
		}
		return 0, err
	}
	returnIDs(stmt, pages, conflict.DoNothing)
	return int64(len(pages)), nil
}

// addFree is add for OnConflict{DoNothing: true}: it leaves out pages whose address is taken, and they get no ID.
func (s *Store) addFree(ctx context.Context, pages []PageInterface) error {
	for _, p := range pages {
		before := *p.GetBasePage()
		if err := s.add(ctx, p); errors.Is(err, ErrSlugTaken) {
			*p.GetBasePage() = before
		} else if err != nil {
			return err
		}
	}
	return nil
}

// returnIDs lets the statement give back the IDs, because GORM reads them and the number of rows from there. With free, GORM passes over
// all of a list that have an ID, and puts what comes back into the others.
func returnIDs(stmt *gorm.Statement, pages []PageInterface, free bool) {
	isList := stmt.ReflectValue.Kind() != reflect.Struct
	var ids []string
	for _, p := range pages {
		id := p.GetBasePage().ID
		if free && isList {
			id = 0
		} else if id == 0 {
			continue
		}
		ids = append(ids, fmt.Sprintf("(%d)", id))
	}
	if len(ids) > 0 {
		stmt.SQL.Reset()
		stmt.SQL.WriteString("SELECT column1 AS id FROM (VALUES " + strings.Join(ids, ",") + ") AS ids")
	}
}

func (s *Store) updateRows(stmt *gorm.Statement) (int64, error) {
	p, isPage := stmt.Dest.(PageInterface)
	if isPage && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0 && p.GetBasePage().ID != 0 { // Save
		if _, hasWhere := stmt.Clauses["WHERE"]; !hasWhere { // GORM only looks whether there is one
			stmt.AddClause(clause.Where{Exprs: []clause.Expression{clause.Eq{Column: "id", Value: p.GetBasePage().ID}}})
		}
		before := *p.GetBasePage()
		err := s.inOne(stmt.Context, func(s *Store) error { return s.save(stmt.Context, p) })
		if err != nil {
			*p.GetBasePage() = before // with what code wants, for the next try
		}
		if errors.Is(err, ErrNotFound) {
			err = gorm.ErrRecordNotFound // and nobody gets a page back that an editor has deleted
		}
		return 1, err
	}
	values, read, err := assignments(stmt)
	if err != nil {
		return 0, err
	}
	var last PageInterface
	n, err := s.each(stmt, "id", func(s *Store, pages []PageInterface) error {
		if err := s.saveMany(stmt.Context, pages, func(p PageInterface) error {
			for f, v := range values {
				if err := f.Set(stmt.Context, reflect.ValueOf(p).Elem(), v); err != nil {
					return err
				}
			}
			if base := p.GetBasePage(); read != nil && read.ID == base.ID {
				base.Path, base.Live = read.Path, read.Live
			}
			return nil
		}); err != nil {
			return err
		}
		for _, p := range pages {
			for f, v := range values {
				if f.Name != "SortOrder" {
					continue
				}
				place, err := strconv.Atoi(fmt.Sprint(v))
				if err == nil {
					err = s.ReorderPage(stmt.Context, p.GetBasePage(), place)
				}
				if err != nil {
					return err
				}
			}
			last = p
		}
		return nil
	})
	if model, ok := stmt.Model.(PageInterface); ok && err == nil && last != nil && model.GetBasePage().ID == last.GetBasePage().ID {
		for f, v := range values { // db.Model(&story).Update
			_ = f.Set(stmt.Context, reflect.ValueOf(model).Elem(), v)
		}
		model.GetBasePage().takePlace(last.GetBasePage())
	}
	return n, err
}

func (s *Store) deleteRows(stmt *gorm.Statement) (int64, error) {
	return s.each(stmt, "depth DESC, id", func(s *Store, pages []PageInterface) error {
		if isDone, err := s.deleteMany(stmt.Context, pages); isDone || err != nil {
			return err
		}
		for _, p := range pages {
			if err := s.DeletePage(stmt.Context, p.GetBasePage(), false); err != nil {
				return err
			}
		}
		return nil
	})
}

// each reads the pages that a statement is about, a thousand at a time, and gives them to fn.
func (s *Store) each(stmt *gorm.Statement, order string, fn func(s *Store, pages []PageInterface) error) (n int64, err error) {
	where, hasWhere := stmt.Clauses["WHERE"]
	var own []uint // those of db.Model(&story) and db.Delete(&stories)
	if k := stmt.ReflectValue.Kind(); k == reflect.Struct || k == reflect.Slice {
		for row := range rowsOf(stmt) {
			if id, isZero := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, row); !isZero {
				own = append(own, id.(uint))
			}
		}
	}
	if !hasWhere && len(own) == 0 && !stmt.DB.AllowGlobalUpdate {
		return 0, gorm.ErrMissingWhereClause
	}
	if !hasWhere { // GORM only looks whether there is one
		stmt.AddClause(clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "1 = 1"}}})
	}
	err = s.inOne(stmt.Context, func(s *Store) error {
		q := s.db.Model(reflect.New(stmt.Schema.ModelType).Interface())
		if hasWhere {
			q.Statement.Clauses["WHERE"] = where
		}
		var ids []uint
		for _, name := range []string{"LIMIT", "ORDER BY"} {
			if c, ok := stmt.Clauses[name]; ok {
				q.Statement.Clauses[name] = c
			}
		}
		if len(own) > 0 {
			q = q.Where("id IN ?", own)
		}
		if err := q.Order(order).Pluck("id", &ids).Error; err != nil {
			return err
		}
		for some := range slices.Chunk(ids, 1000) { // a statement holds a limited number of values
			list := reflect.New(reflect.SliceOf(reflect.PointerTo(stmt.Schema.ModelType)))
			if err := s.db.Where("id IN ?", some).Order(order).Find(list.Interface()).Error; err != nil {
				return err
			}
			pages := make([]PageInterface, list.Elem().Len())
			for i := range pages {
				pages[i] = list.Elem().Index(i).Interface().(PageInterface)
			}
			if err := fn(s, pages); err != nil {
				return err
			}
			n += int64(len(pages))
		}
		return nil
	})
	return n, err
}

// notByHand are the columns that GoTail sets, with what to do instead.
var notByHand = map[string]string{
	"id": "", "path": ": change parent_id or slug", "depth": ": change parent_id", "numchild": "", "content_type": "", "created_at": "", "updated_at": "",
	"live": ": change published_at", "has_unpublished_changes": "", "first_published_at": ": change published_at", "last_published_at": "", "latest_revision_id": "",
}

// assignments are the values of Update and Updates by their fields. read is the page that they come from, if they come from one.
func assignments(stmt *gorm.Statement) (values map[*schema.Field]any, read *BasePage, err error) {
	var given map[string]any
	switch dest := stmt.Dest.(type) {
	case map[string]any:
		given = dest
	case *map[string]any:
		given = *dest
	default:
		return fieldsOf(stmt)
	}
	values = map[*schema.Field]any{}
	selected, isRestricted := stmt.SelectAndOmitColumns(false, true)
	for name, v := range given {
		f := stmt.Schema.LookUpField(name)
		if f == nil || f.DBName == "" {
			return nil, nil, fmt.Errorf("page: %s has no field %q", stmt.Schema.Name, name)
		}
		if on, isNamed := selected[f.DBName]; isNamed && !on || !isNamed && isRestricted {
			continue
		}
		if instead, isOurs := notByHand[f.DBName]; isOurs {
			return nil, nil, fmt.Errorf("page: GoTail sets %q itself%s", f.DBName, instead)
		}
		switch v.(type) {
		case clause.Expression, *gorm.DB:
			return nil, nil, fmt.Errorf("page: %q needs a value, and not one that the database calculates: read the pages, change them and call Save", f.DBName)
		}
		values[f] = v
	}
	return values, nil, nil
}

// fieldsOf is assignments for Updates with a struct, and for Save with Select or Omit.
func fieldsOf(stmt *gorm.Statement) (values map[*schema.Field]any, read *BasePage, err error) {
	from := reflect.Indirect(reflect.ValueOf(stmt.Dest))
	if from.Kind() != reflect.Struct || from.Type() != stmt.Schema.ModelType {
		return nil, nil, fmt.Errorf("page: Updates needs a %s or a map, and not a %T", stmt.Schema.ModelType, stmt.Dest)
	}
	if !from.CanAddr() { // db.Model(&story).Updates(models.Story{…})
		own := reflect.New(from.Type()).Elem()
		own.Set(from)
		from = own
	}
	values, read = map[*schema.Field]any{}, from.Addr().Interface().(PageInterface).GetBasePage()
	selected, isRestricted := stmt.SelectAndOmitColumns(false, true)
	for _, f := range stmt.Schema.Fields {
		if _, isOurs := notByHand[f.DBName]; isOurs || f.DBName == "" || f.Name == "SortOrder" {
			continue
		}
		v, isZero := f.ValueOf(stmt.Context, from)
		if on, isNamed := selected[f.DBName]; isNamed && !on || !isNamed && (isRestricted || isZero) {
			continue
		}
		values[f] = v
	}
	return values, read, nil
}

// inOne runs fn with a store in a transaction, after that has got its turn: SQLite refuses one that reads first when another has saved
// since.
func (s *Store) inOne(ctx context.Context, fn func(s *Store) error) error {
	return s.change(ctx, func(tx *gorm.DB) error {
		own := *s
		own.db, own.hasTurn = tx, true
		return fn(&own)
	})
}
