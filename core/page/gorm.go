package page

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/cleancommit"
	"gotail.org/internal/instead"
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
	isBase := of != reads && stmt.Schema != nil && stmt.Schema.ModelType == reflect.TypeFor[BasePage]() && !instead.IsOwn(db)
	if isBase && of == creates {
		if conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict); conflict.DoNothing && allStored(stmt) {
			instead.Do(stmt, func(*gorm.DB, *instead.End) (int64, error) { return 0, nil }) // as in createRows
			return
		}
		_ = db.AddError(errNoType)
	}
	if !ok && !isBase || stmt.Table != stmt.Schema.Table || db.Error != nil {
		return
	}
	if isBase {
		usePlain(db)
	} else {
		usePlainType(db, contentType, stmt.Schema.ModelType)
	}
	if of != creates {
		askPlain(db)
	}
	if of == reads && db.Plugins[typeReader{}.Name()] == nil {
		if (typeReader{}).read(db); !db.DryRun {
			stmt.ConnPool = &lent{stmt.ConnPool, stmt}
		}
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
	if _, ok := LookupPageType(contentType); !ok && !isBase {
		_ = db.AddError(fmt.Errorf("page: %s is not registered: call app.RegisterPageType", contentType))
		return
	}
	instead.Plain(stmt)
	found, undo, err := cleancommit.Found(stmt, of)
	e, _ := found.(*early)
	if e == nil {
		e, undo = &early{}, func() {}
	}
	instead.Do(stmt, func(db *gorm.DB, end *instead.End) (n int64, _ error) {
		if err != nil {
			return 0, err
		}
		s := storeFor(stmt, db, end)
		s.isAsked, s.seen = e.isAsked, e.seen
		switch of {
		case creates:
			n, err = s.createRows(stmt, e.along)
		case updates:
			n, err = s.updateRows(stmt)
		default:
			n, err = s.deleteRows(stmt)
		}
		if err != nil {
			undo()
		}
		return n, err
	})
}

// storeFor is a store for one statement of the project. Its signals wait for the end of that.
func storeFor(stmt *gorm.Statement, db *gorm.DB, end *instead.End) *Store {
	s := NewStore(db)
	s.end = end
	if own := defaultStore.Load(); own.isPlain {
		s.isPlain, s.hasTrash = true, true
	}
	if of, _ := stateOf(stmt.DB); of.isNewest {
		s.inRevision, s.also = true, func(tx *gorm.DB, p PageInterface) error { return recordRevision(stmt.Context, tx, p) }
	}
	return s
}

// after runs fn when the change is stored: now, or at the end of the statement of GORM that it is a part of.
func (s *Store) after(fn func()) {
	if s.end == nil {
		fn()
		return
	}
	s.end.Stored(fn)
}

// createRows is for Create, and for Save with a list, in which some may be there already. along has those that only came along.
func (s *Store) createRows(stmt *gorm.Statement, along map[uint]reflect.Value) (n int64, err error) {
	conflict, isUpsert := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if conflict.DoNothing && allStored(stmt) {
		return 0, nil // a page that another model refers to, which GORM wants to be there
	}
	var pages []PageInterface
	var giveBack []func()
	for row := range instead.RowsOf(stmt) {
		if row.Kind() != reflect.Struct || !row.CanAddr() {
			return 0, fmt.Errorf("page: Create needs a pointer to a %s, or a list of them", stmt.Schema.Name)
		}
		if _, isThere := along[row.Addr().Interface().(based).GetBasePage().ID]; isThere {
			continue
		}
		own, give := s.end.Keep(stmt.Schema, row)
		pages, giveBack = append(pages, own.Addr().Interface().(PageInterface)), append(giveBack, give)
	}
	err = s.inOne(stmt.Context, func(s *Store) (err error) {
		var made int
		if len(pages) > 0 {
			made, err = s.createAll(stmt.Context, pages, conflict.DoNothing, isUpsert)
		}
		if n = int64(made); err == nil && len(along) > 0 && !conflict.DoNothing {
			n += int64(len(along))
			err = s.giveSome(stmt, along, conflict.DoUpdates)
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	for _, give := range giveBack {
		give()
	}
	var ids []uint
	for row := range instead.RowsOf(stmt) {
		ids = append(ids, row.Addr().Interface().(based).GetBasePage().ID)
	}
	instead.ReturnIDs(stmt, ids)
	return n, nil
}

// along finds the rows of a Create that are stored already and that GORM only saves because another row leads to them, such as the stories
// of a writer. They are not stored as a whole: an editor may have changed them since somebody has read them.
func (s *Store) along(stmt *gorm.Statement, conflict clause.OnConflict) (map[uint]reflect.Value, error) {
	if !conflict.DoNothing && len(conflict.DoUpdates) == 0 {
		return nil, nil
	}
	given := map[uint]reflect.Value{}
	for row := range instead.RowsOf(stmt) {
		if row.Kind() == reflect.Struct && row.CanAddr() {
			given[row.Addr().Interface().(based).GetBasePage().ID] = row
		}
	}
	delete(given, 0)
	there := map[uint]reflect.Value{}
	for some := range slices.Chunk(slices.Collect(maps.Keys(given)), 1000) {
		var ids []uint
		if err := s.db.WithContext(stmt.Context).Unscoped().Model(&BasePage{}).Where("id IN ?", some).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		for _, id := range ids {
			there[id] = given[id]
		}
	}
	return there, nil
}

// giveSome gives stored pages the columns that a Create has for them, such as writer_id. given has its rows.
func (s *Store) giveSome(stmt *gorm.Statement, given map[uint]reflect.Value, updates clause.Set) error {
	give := func(p PageInterface) (isOther bool, err error) {
		into := reflect.ValueOf(p).Elem()
		for _, a := range updates {
			f, value := stmt.Schema.LookUpField(a.Column.Name), a.Value
			if from, isColumn := value.(clause.Column); isColumn && from.Table == "excluded" { // what the Create has
				if f = stmt.Schema.LookUpField(from.Name); f != nil {
					value, _ = f.ValueOf(stmt.Context, given[p.GetBasePage().ID])
				}
			}
			isOurs := true
			if f != nil && f.DBName != "" {
				_, isOurs = notByHand[f.DBName]
			}
			if isOurs {
				return false, fmt.Errorf("page: a Create cannot change %q of a %s that is there: read that, change it and save it", a.Column.Name, stmt.Schema.Name)
			}
			was := f.ReflectValueOf(stmt.Context, into).Interface()
			if err := f.Set(stmt.Context, into, value); err != nil {
				return false, err
			}
			isOther = isOther || !instead.Same(was, f.ReflectValueOf(stmt.Context, into).Interface())
		}
		return isOther, nil
	}
	about := func(db *gorm.DB) *gorm.DB {
		return db.Model(reflect.New(stmt.Schema.ModelType).Interface()).Where("id IN ?", slices.Collect(maps.Keys(given)))
	}
	_, err := s.read(stmt, about, "id", false, func([]uint) error { return nil }, func(pages []PageInterface) error {
		var others []PageInterface
		for _, p := range pages {
			copied := reflect.New(reflect.TypeOf(p).Elem())
			copied.Elem().Set(reflect.ValueOf(p).Elem())
			instead.Separate(stmt.Schema, copied.Elem())
			if isOther, err := give(copied.Interface().(PageInterface)); err != nil {
				return err
			} else if isOther {
				others = append(others, p)
			}
		}
		if len(others) == 0 {
			return nil
		}
		return s.saveMany(stmt.Context, others, func(p PageInterface) error { _, err := give(p); return err })
	})
	return err
}

func (s *Store) createAll(ctx context.Context, pages []PageInterface, onlyFree, isUpsert bool) (n int, err error) {
	n = len(pages)
	err = s.inOne(ctx, func(s *Store) (err error) {
		if onlyFree {
			n, err = s.addFree(ctx, pages)
			return err
		}
		if isDone, err := s.addMany(ctx, pages); isDone || err != nil {
			return err
		}
		if isUpsert {
			return s.saveList(ctx, pages)
		}
		for _, p := range pages {
			if err := s.add(ctx, p); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// addFree is add for OnConflict{DoNothing: true}: it leaves out pages whose address is taken, and they get no ID.
func (s *Store) addFree(ctx context.Context, pages []PageInterface) (n int, err error) {
	for _, p := range pages {
		before := *p.GetBasePage()
		if err := s.add(ctx, p); errors.Is(err, ErrSlugTaken) {
			*p.GetBasePage() = before
		} else if err != nil {
			return 0, err
		} else {
			n++
		}
	}
	return n, nil
}

// savedPage is the page of a Save.
func savedPage(stmt *gorm.Statement) (p PageInterface, isSave bool) {
	p, isPage := stmt.Dest.(PageInterface)
	return p, isPage && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0 && p.GetBasePage().ID != 0
}

// changeOf is what an Update does to each of its pages, and the values that it has for them.
func (s *Store) changeOf(stmt *gorm.Statement) (values map[*schema.Field]any, change func(p PageInterface) error, err error) {
	values, read, err := assignments(stmt)
	if err != nil {
		return nil, nil, err
	}
	isBase := stmt.Schema.ModelType == reflect.TypeFor[BasePage]()
	return values, func(p PageInterface) error {
		into := reflect.ValueOf(p).Elem()
		if isBase {
			into = reflect.ValueOf(p.GetBasePage()).Elem()
		}
		for f, v := range values {
			if err := f.Set(stmt.Context, into, v); err != nil {
				return err
			}
		}
		if s.end.IsLater { // the project may use its values for something else until then
			instead.Separate(stmt.Schema, into)
		}
		if base := p.GetBasePage(); read != nil && read.ID == base.ID && read.Path != "" { // or nobody has read where it is, and whether it is online
			base.Path, base.Live = read.Path, read.Live
		}
		return nil
	}, nil
}

func (s *Store) updateRows(stmt *gorm.Statement) (int64, error) {
	if p, isSave := savedPage(stmt); isSave {
		_, hasWhere := stmt.Clauses["WHERE"]
		about, err := instead.About(stmt)
		if err != nil {
			return 0, err
		}
		n := int64(1)
		own, giveBack := s.end.Keep(stmt.Schema, reflect.ValueOf(p).Elem())
		p = own.Addr().Interface().(PageInterface)
		before := *p.GetBasePage()
		err = s.inOne(stmt.Context, func(s *Store) error {
			if hasWhere { // Select("*").Where("version = ?", 3).Updates(&story)
				db := s.db.WithContext(stmt.Context)
				if stmt.Unscoped {
					db = db.Unscoped().Session(&gorm.Session{})
				}
				if err := about(db).Count(&n).Error; err != nil || n == 0 {
					return err
				}
			}
			if stmt.Unscoped {
				if err := s.bringBack(stmt.Context, p); err != nil {
					return err
				}
			}
			return s.save(stmt.Context, p)
		})
		if err != nil {
			*p.GetBasePage() = before // with what code wants, for the next try
		}
		if errors.Is(err, ErrNotFound) {
			err = gorm.ErrRecordNotFound // and nobody gets a page back that an editor has deleted
		}
		if err == nil && n > 0 {
			giveBack()
		}
		return n, err
	}
	values, change, err := s.changeOf(stmt)
	if err != nil {
		return 0, err
	}
	about, err := instead.About(stmt)
	if err != nil {
		return 0, err
	}
	held, changed := map[uint]reflect.Value{}, map[uint]*BasePage{}
	for row := range instead.RowsOf(stmt) { // db.Model(&story).Update, or db.Model(&stories).Update
		if row.Kind() == reflect.Struct && row.CanAddr() {
			held[row.Addr().Interface().(based).GetBasePage().ID] = row
		}
	}
	delete(held, 0)
	n, err := s.each(stmt, about, "id", values, func(s *Store, pages []PageInterface) error {
		for _, p := range pages {
			if base := p.GetBasePage(); held[base.ID].IsValid() {
				changed[base.ID] = base
			}
		}
		if len(values) == 0 {
			return nil
		}
		for _, base := range basesOf(pages) {
			if base.DeletedAt.Valid {
				return errInTrash(base)
			}
		}
		if err := s.saveMany(stmt.Context, pages, func(p PageInterface) error {
			if err := change(p); err != nil || len(s.seen) == 0 {
				return err
			}
			model, err := instead.SchemaOf(s.db, p)
			if err == nil {
				s.seen.Give(stmt.Context, model, reflect.ValueOf(p).Elem())
			}
			return err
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
		}
		return nil
	})
	for id, stored := range changed {
		if err != nil {
			break
		}
		row := held[id]
		base := row.Addr().Interface().(based).GetBasePage()
		for f, v := range values {
			_ = f.Set(stmt.Context, row, v)
		}
		base.takePlace(stored)
		if base.DeletedAt.Valid && !stored.DeletedAt.Valid {
			base.DeletedAt, base.Slug = stored.DeletedAt, stored.Slug
			s.stampURL(stmt.Context, base)
		}
	}
	if err == nil && n == 0 && stmt.Schema.ModelType == reflect.TypeFor[BasePage]() && slices.Equal(stmt.Selects, []string{"*"}) { // Save, which would go on with a Create
		err = gorm.ErrRecordNotFound
	}
	return n, err
}

// based is a page of any type, or only what all of them have.
type based interface{ GetBasePage() *BasePage }

// deleteRows takes the pages below along for db.Select("Children").Delete(&story), as GORM does with what a row has.
func (s *Store) deleteRows(stmt *gorm.Statement) (int64, error) {
	s.hasTrash = s.hasTrash && !stmt.Unscoped
	order, withChildren := "depth DESC, id", slices.Contains(stmt.Selects, "Children")
	if withChildren {
		order = "depth, id"
	}
	at := map[uint]gorm.DeletedAt{}
	about, err := instead.About(stmt)
	if err != nil {
		return 0, err
	}
	n, err := s.each(stmt, about, order, nil, func(s *Store, pages []PageInterface) error {
		pages, err := s.deleteTrashed(stmt.Context, pages)
		if err != nil {
			return err
		}
		isDone, err := s.deleteMany(stmt.Context, pages)
		if err != nil {
			return err
		}
		for _, base := range basesOf(pages) {
			if !isDone {
				err := s.DeletePage(stmt.Context, base, withChildren)
				if withChildren && errors.Is(err, ErrNotFound) {
					base.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: s.hasTrash} // it went along with one above it
				} else if err != nil {
					return err
				}
			}
			at[base.ID] = base.DeletedAt
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for row := range instead.RowsOf(stmt) { // db.Delete(&story), and then GORM fills it in as well
		if row.Kind() == reflect.Struct && row.CanAddr() {
			if base := row.Addr().Interface().(based).GetBasePage(); at[base.ID].Valid {
				base.DeletedAt = at[base.ID]
			}
		}
	}
	return n, nil
}

// each gives the pages that a statement is about to fn. When values, which an Update has for them, empty deleted_at, they come back from the
// trash bin first.
func (s *Store) each(stmt *gorm.Statement, about func(db *gorm.DB) *gorm.DB, order string, values map[*schema.Field]any, fn func(s *Store, pages []PageInterface) error) (n int64, err error) {
	err = s.inOne(stmt.Context, func(s *Store) (err error) {
		n, err = s.read(stmt, about, order, values == nil,
			func(ids []uint) error { return s.restoreRows(stmt, ids, values) },
			func(pages []PageInterface) error { return fn(s, pages) })
		return err
	})
	return n, err
}

// read finds the pages that a statement is about, and gives them to fn, a thousand at a time. begin gets all their IDs before that.
func (s *Store) read(stmt *gorm.Statement, about func(db *gorm.DB) *gorm.DB, order string, isDelete bool, begin func(ids []uint) error, fn func(pages []PageInterface) error) (n int64, err error) {
	db := s.db.WithContext(stmt.Context)
	if stmt.Unscoped {
		db = db.Unscoped().Session(&gorm.Session{})
	}
	var ids []uint
	if err := about(db).Order(order).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if err := begin(ids); err != nil {
		return 0, err
	}
	for some := range slices.Chunk(ids, 1000) { // a statement holds a limited number of values
		q := db.Where("id IN ?", some).Order(order)
		var pages []PageInterface
		if stmt.Schema.ModelType == reflect.TypeFor[BasePage]() {
			if pages, err = ofAnyType(stmt.Context, s.db, q, isDelete); err != nil {
				return 0, err
			}
		} else {
			list := reflect.New(reflect.SliceOf(reflect.PointerTo(stmt.Schema.ModelType)))
			if err := q.Find(list.Interface()).Error; err != nil {
				return 0, err
			}
			for i := range list.Elem().Len() {
				pages = append(pages, list.Elem().Index(i).Interface().(PageInterface))
			}
		}
		if len(pages) == 0 { // somebody has deleted them meanwhile
			continue
		}
		if err := fn(pages); err != nil {
			return 0, err
		}
		n += int64(len(pages))
	}
	return n, nil
}

// ofAnyType reads pages for a statement about a BasePage, such as the one that a signal gets. To be deleted they need no type.
func ofAnyType(ctx context.Context, db, q *gorm.DB, isDelete bool) (pages []PageInterface, err error) {
	var bases []BasePage
	if err := q.Find(&bases).Error; err != nil {
		return nil, err
	}
	if isDelete {
		for _, base := range bases {
			pages = append(pages, &OrphanPage{base})
		}
		return pages, nil
	}
	for _, base := range bases {
		if _, isKnown := LookupPageType(base.ContentType); !isKnown {
			return nil, fmt.Errorf("page: “%s” is a %s, which this program does not know: call app.RegisterPageType", base.Title, base.ContentType)
		}
	}
	return materialize(ctx, db, bases, func(PageInterface) bool { return true })
}

// notByHand are the columns that GoTail sets, with what to do instead.
var notByHand = map[string]string{
	"id": "", "path": ": change parent_id or slug", "depth": ": change parent_id", "numchild": "", "content_type": "", "created_at": "", "updated_at": "",
	"live": ": change published_at", "has_unpublished_changes": "", "first_published_at": ": change published_at", "last_published_at": "", "latest_revision_id": "",
	deletedAt: ": call Delete, or Unscoped with nil to bring a page back",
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
		if instead, isOurs := notByHand[f.DBName]; isOurs && !bringsBack(stmt, f, v) {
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
	values, read = map[*schema.Field]any{}, from.Addr().Interface().(based).GetBasePage()
	selected, isRestricted := stmt.SelectAndOmitColumns(false, true)
	for _, f := range stmt.Schema.Fields {
		v, isZero := f.ValueOf(stmt.Context, from)
		if _, isOurs := notByHand[f.DBName]; isOurs && !bringsBack(stmt, f, v) || f.DBName == "" || f.Name == "SortOrder" {
			continue
		}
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
