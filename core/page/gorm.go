package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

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
	instead.Do(stmt, func(db *gorm.DB, end *instead.End) (int64, error) { return storeFor(stmt, db, end).do(of, stmt) })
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

func (s *Store) do(of part, stmt *gorm.Statement) (int64, error) {
	switch of {
	case creates:
		return s.createRows(stmt)
	case updates:
		return s.updateRows(stmt)
	}
	return s.deleteRows(stmt)
}

// after runs fn when the change is stored: now, or at the end of the statement of GORM that it is a part of.
func (s *Store) after(fn func()) {
	if s.end == nil {
		fn()
		return
	}
	s.end.Stored(fn)
}

// createRows is for Create, and for Save with a list, in which some may be there already.
func (s *Store) createRows(stmt *gorm.Statement) (int64, error) {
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
		own, give := s.end.Keep(stmt.Schema, row)
		pages, giveBack = append(pages, own.Addr().Interface().(PageInterface)), append(giveBack, give)
	}
	before := make([]BasePage, len(pages))
	for i, p := range pages {
		before[i] = *p.GetBasePage()
	}
	err := s.showAll(stmt, pages, func(p *BasePage) bool { return p.ID == 0 || !isUpsert || conflict.DoNothing })
	if err == nil {
		err = s.createAll(stmt.Context, pages, conflict.DoNothing, isUpsert)
	}
	if err != nil {
		for i, p := range pages { // or the next try would look like a page that is there
			*p.GetBasePage() = before[i]
		}
		return 0, err
	}
	ids := make([]uint, len(pages))
	for i, p := range pages {
		giveBack[i]()
		ids[i] = p.GetBasePage().ID
	}
	instead.ReturnIDs(stmt, ids)
	return int64(len(pages)), nil
}

func (s *Store) createAll(ctx context.Context, pages []PageInterface, onlyFree, isUpsert bool) error {
	return s.inOne(ctx, func(s *Store) error {
		if onlyFree {
			return s.addFree(ctx, pages)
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

func (s *Store) updateRows(stmt *gorm.Statement) (int64, error) {
	p, isPage := stmt.Dest.(PageInterface)
	if isPage && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0 && p.GetBasePage().ID != 0 { // Save
		if _, hasWhere := stmt.Clauses["WHERE"]; !hasWhere { // GORM only looks whether there is one
			stmt.AddClause(clause.Where{Exprs: []clause.Expression{clause.Eq{Column: "id", Value: p.GetBasePage().ID}}})
		}
		own, giveBack := s.end.Keep(stmt.Schema, reflect.ValueOf(p).Elem())
		p = own.Addr().Interface().(PageInterface)
		before := *p.GetBasePage()
		err := s.showAll(stmt, []PageInterface{p}, func(*BasePage) bool { return false })
		if err == nil {
			err = s.inOne(stmt.Context, func(s *Store) error {
				if stmt.Unscoped {
					if err := s.bringBack(stmt.Context, p); err != nil {
						return err
					}
				}
				return s.save(stmt.Context, p)
			})
		}
		if err != nil {
			*p.GetBasePage() = before // with what code wants, for the next try
		}
		if errors.Is(err, ErrNotFound) {
			err = gorm.ErrRecordNotFound // and nobody gets a page back that an editor has deleted
		}
		if err == nil {
			giveBack()
		}
		return 1, err
	}
	values, read, err := assignments(stmt)
	if err != nil {
		return 0, err
	}
	about, err := instead.About(stmt)
	if err != nil {
		return 0, err
	}
	isBase := stmt.Schema.ModelType == reflect.TypeFor[BasePage]()
	change := func(p PageInterface) error {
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
		if base := p.GetBasePage(); read != nil && read.ID == base.ID {
			base.Path, base.Live = read.Path, read.Live
		}
		return nil
	}
	if _, isBack := values[stmt.Schema.LookUpField(deletedAt)]; !isBack && len(values) > 0 {
		if err := s.showChanged(stmt, about, change); err != nil {
			return 0, err
		}
	}
	var last PageInterface
	n, err := s.each(stmt, about, "id", values, func(s *Store, pages []PageInterface) error {
		if last = pages[len(pages)-1]; len(values) == 0 {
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
	if model, ok := stmt.Model.(based); ok && err == nil && last != nil && model.GetBasePage().ID == last.GetBasePage().ID {
		for f, v := range values { // db.Model(&story).Update
			_ = f.Set(stmt.Context, reflect.ValueOf(model).Elem(), v)
		}
		base, stored := model.GetBasePage(), last.GetBasePage()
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
