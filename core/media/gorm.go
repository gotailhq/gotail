package media

import (
	"cmp"
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/together"
)

// GORM asks the type of every field whether it takes part in a statement, see internal/instead. This one does it for Upload and DeletedAt: a
// statement with a new file, or that puts something into the trash bin or brings it back, is done here. Every other one is plain GORM.
type fileHook struct{}

func (fileHook) CreateClauses(f *schema.Field) []clause.Interface {
	refuseUnstored(f.Schema)
	return []clause.Interface{storing{isNew: true}}
}

func (fileHook) UpdateClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{storing{}}
}

// refuseUnstored keeps a row out of the database whose file is still in Upload. A statement that does not ask the types of the fields
// would store it, such as one with Unscoped or with another table.
func refuseUnstored(s *schema.Schema) {
	file := s.LookUpField("File")
	if file == nil {
		return
	}
	valueOf := file.ValueOf
	file.ValueOf = func(ctx context.Context, v reflect.Value) (any, bool) {
		if row := rowIn(v); row != nil && *row.parts().upload != nil {
			return unstored{}, false
		}
		return valueOf(ctx, v)
	}
}

type unstored struct{}

func (unstored) Value() (driver.Value, error) {
	return nil, errors.New("media: this statement cannot store what is in Upload: it has to be for the table of the library, and without Unscoped")
}

// known tells which library belongs to a handle.
type known struct{ library atomic.Pointer[Store] }

func (*known) Name() string              { return "gotail:media" }
func (*known) Initialize(*gorm.DB) error { return nil }

func (s *Store) know() {
	if s.db == nil || s.storage == nil {
		return
	}
	k, ok := s.db.Plugins[(*known)(nil).Name()].(*known)
	if !ok {
		k = &known{}
		_ = s.db.Use(k)
		cleancommit.UseGuard(s.db)
	}
	k.library.Store(s)
}

// LibraryOf is for GoTail itself: the library that belongs to a handle, or nil in a program without gotail.New.
func LibraryOf(db *gorm.DB) *Store {
	if k, ok := db.Plugins[(*known)(nil).Name()].(*known); ok {
		return k.library.Load()
	}
	if s := defaultStore.Load(); s != nil && s.storage != nil {
		return s
	}
	return nil
}

// takesPart reports whether a statement is one that GORM would write for a model now.
func takesPart(stmt *gorm.Statement) bool {
	return stmt.DB.Error == nil && !stmt.DB.DryRun && stmt.SQL.Len() == 0 && stmt.Table == stmt.Schema.Table
}

// shelfFor finds the library, which is nil in a program without gotail.New, and the half of it that a statement is about. isOurs is false for
// a model of the project that is not the one of the library.
func shelfFor(stmt *gorm.Statement) (library *Store, sh *shelf, isOurs bool) {
	model := reflect.New(stmt.Schema.ModelType).Interface().(filed)
	if library = LibraryOf(stmt.DB); library != nil {
		return library, model.shelf(), isPlain(model) || reflect.TypeOf(model) == reflect.TypeOf(model.shelf().blank())
	}
	own := *model.shelf()
	own.blank = func() filed { return reflect.New(stmt.Schema.ModelType).Interface().(filed) }
	return nil, &own, true
}

type storing struct {
	instead.Clause
	isNew bool
}

// filesOf finds the rows of a statement that have a new file.
func (of storing) filesOf(stmt *gorm.Statement) ([]filed, error) {
	if of.isNew {
		return newFiles(stmt)
	}
	return newFile(stmt)
}

// Early receives the new files of a statement and lets the project look at their rows, see cleancommit.Early. It also refuses what nobody
// may do.
func (of storing) Early(stmt *gorm.Statement) (found any, undo func(), err error) {
	if !takesPart(stmt) {
		return nil, nil, nil
	}
	instead.Plain(stmt)
	library, sh, isOurs := shelfFor(stmt)
	rows, err := of.filesOf(stmt)
	if err == nil && isOurs {
		err = refusesByHand(stmt, sh, of.isNew)
	}
	if err == nil && isOurs && of.isNew {
		err = needsFile(stmt)
	}
	switch {
	case err != nil:
		return nil, nil, err
	case rows == nil:
		if isOurs && !of.isNew && library != nil && restores(stmt) {
			err = library.hasKept(stmt, sh)
		}
		return []*change(nil), func() {}, err
	case library == nil:
		return nil, nil, errors.New("media: only the program with gotail.New can store what is in Upload, because it knows where the files are")
	case !isOurs:
		return nil, nil, fmt.Errorf("media: Upload is for the library, and %s is not its model: see ImageModel and DocumentModel in gotail.Config", stmt.Schema.ModelType)
	}
	s, all := library.or(instead.Handle(stmt)), make([]*change, len(rows))
	for i, row := range rows {
		all[i] = begin(stmt, row)
	}
	undo = func() { s.undo(stmt.Context, all...) }
	if of.isNew {
		err = s.prepareCreate(stmt, all)
	} else {
		err = s.prepareChange(stmt, all[0])
	}
	if err != nil {
		undo()
		return nil, nil, err
	}
	return all, undo, nil
}

func (of storing) ModifyStatement(stmt *gorm.Statement) {
	if !takesPart(stmt) {
		return
	}
	found, _, err := cleancommit.Found(stmt, of)
	all, _ := found.([]*change)
	library, sh, isOurs := shelfFor(stmt)
	if err == nil && len(all) == 0 && (of.isNew || !isOurs || !restores(stmt)) { // GORM does it
		if isOurs { // also in a program without the files: it may have read the row before somebody has replaced one
			keepFile(stmt, sh, of.isNew)
		}
		return
	}
	instead.Do(stmt, func(db *gorm.DB, end *instead.End) (int64, error) {
		switch s := library.or(db); {
		case err != nil:
			return 0, err
		case len(all) == 0:
			return s.restore(stmt, sh, library, end)
		case of.isNew:
			return s.create(stmt, all, library, end)
		default:
			return s.update(stmt, all[0], library, end)
		}
	})
}

// isPlain reports whether row is an image or a document without fields of a project.
func isPlain(row filed) bool {
	switch row.(type) {
	case *Image, *Document:
		return true
	}
	return false
}

// takes reports whether Select and Omit let a statement have a field, which may have two names. GORM itself never has one without a column.
func takes(stmt *gorm.Statement, field ...string) bool {
	isIn := func(names []string) bool {
		return slices.ContainsFunc(names, func(name string) bool {
			return name == "*" || slices.ContainsFunc(field, func(f string) bool { return strings.EqualFold(name, f) })
		})
	}
	return !isIn(stmt.Omits) && (len(stmt.Selects) == 0 || isIn(stmt.Selects))
}

// newFiles returns the rows of a Create, or of a Save with a list, or nothing when none of them has a new file.
func newFiles(stmt *gorm.Statement) (rows []filed, err error) {
	if stmt.ReflectValue.Kind() == reflect.Map || !takes(stmt, "Upload") {
		return nil, nil
	}
	var files []io.Reader
	for v := range instead.RowsOf(stmt) {
		row := rowIn(v)
		if row == nil {
			return nil, nil // GORM says what is wrong
		}
		rows = append(rows, row)
		file := *row.parts().upload
		if file == nil {
			continue
		}
		if !v.CanAddr() {
			return nil, fmt.Errorf("media: Create needs a pointer to a %s, or a list of them", stmt.Schema.Name)
		}
		if reflect.TypeOf(file).Comparable() && slices.Contains(files, file) {
			return nil, errOneFile
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		return nil, nil
	}
	return rows, nil
}

// needsFile refuses a new image or document without a file, which nobody could show. FirstOrCreate loses an Upload that is in Attrs, because
// that has no column. A row of the project may refer to one that is there and know only its ID: GORM saves that along, and its file stays.
func needsFile(stmt *gorm.Statement) error {
	if stmt.ReflectValue.Kind() == reflect.Map || !takes(stmt, "Upload") {
		return nil
	}
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	isAlong := conflict.DoNothing || len(conflict.DoUpdates) > 0 && !conflict.UpdateAll && !slices.ContainsFunc(conflict.DoUpdates, setsFile)
	for v := range instead.RowsOf(stmt) {
		row := rowIn(v)
		if row == nil || isAlong && *row.parts().id != 0 {
			continue
		}
		if *row.parts().upload == nil && *row.parts().file == "" {
			return fmt.Errorf("media: %s has no file: put one into Upload", stmt.Schema.Name)
		}
	}
	return nil
}

var errOneFile = errors.New("media: an Upload is for one image or document, because a file is read only once")

// newFile returns the row that an Update has with a new file, or nothing without one. The file of a map is in an empty row.
func newFile(stmt *gorm.Statement) ([]filed, error) {
	if !takes(stmt, "Upload") {
		return nil, nil
	}
	values, isMap := stmt.Dest.(map[string]any)
	if at, ok := stmt.Dest.(*map[string]any); ok && at != nil {
		values, isMap = *at, true
	}
	if !isMap {
		dest := reflect.ValueOf(stmt.Dest)
		row := rowIn(dest)
		if row == nil || *row.parts().upload == nil {
			return nil, nil
		}
		if dest.Kind() != reflect.Pointer { // db.Model(&photo).Updates(media.Image{…}), of which row is a copy
			stmt.Dest = row
		}
		return []filed{row}, nil
	}
	row := reflect.New(stmt.Schema.ModelType).Interface().(filed)
	for _, name := range []string{"Upload", "upload"} {
		switch file := values[name].(type) {
		case nil:
		case io.Reader:
			*row.parts().upload = file
		default:
			return nil, fmt.Errorf("media: Upload needs an io.Reader, and not a %T", file)
		}
	}
	if *row.parts().upload == nil {
		return nil, nil
	}
	values = maps.Clone(values)
	delete(values, "Upload")
	delete(values, "upload")
	stmt.Dest = values
	return []filed{row}, nil
}

// change is what a statement does to one row.
type change struct {
	row    filed        // as the project has it
	model  reflect.Type // of the statement: GORM calls its methods, such as BeforeSave
	was    func()
	file   io.Reader  // what was in Upload
	in     *incoming  // the same on its way, or nil
	seen   filed      // what the library had before, unless the statement stores all of record anyway
	record filed      // what it gets, of its own model
	set    clause.Set // what the statement had for some columns when the project looked at record
	isNew  bool
	isDone bool
	hadOne bool // another file, which is a former one now
}

func begin(stmt *gorm.Statement, row filed) *change {
	v := reflect.ValueOf(row).Elem()
	was := reflect.New(v.Type()).Elem()
	was.Set(v)
	upload := row.parts().upload
	c := &change{row: row, model: stmt.Schema.ModelType, was: func() { v.Set(was) }, file: *upload}
	*upload = nil
	return c
}

// undo leaves no traces of a change that has failed, so that the project can try it again.
func (s *Store) undo(ctx context.Context, all ...*change) {
	_, inTx := s.db.Statement.ConnPool.(gorm.TxCommitter)
	for _, c := range all {
		c.was()
		if c.in == nil {
			continue
		}
		*c.row.parts().upload = c.in.again()
		switch file := *c.in.file; {
		case file == "":
		case inTx && ctx.Err() != nil: // the request has taken its transaction along, which has stored nothing and answers no question
			s.dropFile(ctx, file)
		default: // unless the row is there: a COMMIT that has failed may have stored it
			s.deleteFile(ctx, c.row.shelf().dir, file)
		}
		c.in.release()
	}
}

// prepareCreate receives the files of a Create, and lets the project look at the rows.
func (s *Store) prepareCreate(stmt *gorm.Statement, all []*change) (err error) {
	ctx, db := stmt.Context, s.db.WithContext(stmt.Context)
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	// GORM names the ID when it saves what belongs to a row of the project, and nothing in a Save with a list. What is new has no ID.
	isByID := conflict.UpdateAll && len(conflict.Columns) == 0 || len(conflict.Columns) == 1 && conflict.Columns[0].Name == "id"
	isThere := func(c *change) bool { return c.file != nil && *c.row.parts().id != 0 }
	if changes := len(conflict.DoUpdates) > 0; (changes || conflict.UpdateAll) && (!isByID || conflict.OnConstraint != "") || changes && slices.ContainsFunc(all, isThere) {
		return errors.New("media: a statement with a new file cannot change what it is in conflict with: read that, set its Upload and save it")
	}
	for _, c := range all {
		c.record, c.isNew = c.row, true
		if c.file == nil {
			continue
		}
		err = gorm.ErrRecordNotFound
		if id := *c.row.parts().id; id != 0 && conflict.UpdateAll { // Save with a list
			seen := c.row.shelf().blank()
			if err = lookup.First(db, seen, id); err == nil {
				err = s.prepareSave(ctx, db, seen, c)
			}
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = s.prepareNew(ctx, db, c)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) create(stmt *gorm.Statement, all []*change, library *Store, end *instead.End) (n int64, err error) {
	ctx := stmt.Context
	conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		s := s.on(tx)
		for _, c := range all {
			if c.isNew {
				err = s.insert(stmt, c, conflict)
			} else {
				_, err = s.exchange(ctx, c, nil)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.undo(ctx, all...)
		return 0, err
	}
	ids, done := make([]uint, len(all)), []*change(nil)
	for i, c := range all {
		if !c.isDone { // there was one already
			s.undo(ctx, c)
			continue
		}
		n++
		ids[i], done = *c.row.parts().id, append(done, c)
		library.finish(ctx, c, end)
	}
	end.Undone(func() { library.undo(ctx, done...) })
	instead.ReturnIDs(stmt, ids)
	return n, nil
}

// prepareNew brings the file of a new row into the storage, and lets the project look at the row.
func (s *Store) prepareNew(ctx context.Context, db *gorm.DB, c *change) (err error) {
	c.row.clean()
	if isPlain(c.row) { // the project may have a model of its own
		c.record = c.row.shelf().blank()
		c.record.become(c.row)
	}
	sh, p := c.record.shelf(), c.record.parts()
	if c.in, err = s.receive(ctx, sh, c.file, extOf(*p.name, calledBy(c.file))); err != nil {
		return err
	}
	*c.in.name, *c.in.x, *c.in.y = cmp.Or(*p.name, *c.in.name), *p.x, *p.y
	if err := s.place(ctx, db, sh, c.in, *c.in.name, *p.title); err != nil {
		return err
	}
	p.take(c.in.parts)
	*p.title = cmp.Or(*p.title, withoutExt(*p.name))
	return s.ask(ctx, db, c.record)
}

// ask lets the project look at a row before it is stored.
func (s *Store) ask(ctx context.Context, db *gorm.DB, record filed) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, record); err != nil {
		return err
	}
	return checkUnique(db, record)
}

// insert stores a new row as the statement would.
func (s *Store) insert(stmt *gorm.Statement, c *change, conflict clause.OnConflict) error {
	db, sh := s.db.WithContext(stmt.Context), c.row.shelf()
	db = db.Session(&gorm.Session{SkipHooks: c.record == c.row}).Omit(append(slices.Clone(stmt.Omits), clause.Associations)...)
	if len(stmt.Selects) > 0 {
		db = db.Select(append(slices.Clone(stmt.Selects), sh.columns...))
	}
	if conflict.DoNothing || conflict.UpdateAll || len(conflict.DoUpdates) > 0 {
		db = db.Clauses(conflict)
	}
	created := db.Create(c.record)
	if created.Error != nil {
		return fmt.Errorf("media: saving %s: %w", sh.kind, cleancommit.ErrorOf(created))
	}
	if c.isDone = created.RowsAffected > 0; c.isDone {
		c.row.become(c.record)
	}
	return nil
}

// prepareChange is for Save, Update and Updates, which have one new file. Without a row c stays without a record.
func (s *Store) prepareChange(stmt *gorm.Statement, c *change) error {
	db := s.db.WithContext(stmt.Context)
	set := instead.Assignments(stmt) // what the statement changes besides
	which, err := instead.AboutEarly(stmt)
	if err != nil {
		return err
	}
	q := db
	if stmt.Unscoped {
		q = q.Unscoped()
	}
	found, err := c.row.shelf().find(which(q).Model(c.row.shelf().blank()).Limit(2))
	switch isSave := stmt.Dest == any(c.row) && slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0; {
	case err != nil || len(found) == 0:
		return err
	case len(found) > 1:
		return errOneFile
	case found[0].parts().deleted.Valid:
		return errInTrash(*found[0].parts().title)
	case isSave:
		return s.prepareSave(stmt.Context, db, found[0], c)
	}
	return s.prepareUpdate(stmt, db, found[0], c, set)
}

func (s *Store) update(stmt *gorm.Statement, c *change, library *Store, end *instead.End) (int64, error) {
	ctx, row := stmt.Context, c.row
	set := callbacks.ConvertToAssignments(stmt) // It also tells the model what has changed.
	if c.record == nil {                        // Save goes on with a Create
		s.undo(ctx, c)
		return 0, nil
	}
	var err error
	if c.seen != nil { // BeforeUpdate, which GORM has called since, may have set a column
		err = c.give(stmt, slices.DeleteFunc(set, func(a clause.Assignment) bool {
			return slices.ContainsFunc(c.set, func(was clause.Assignment) bool { return was.Column == a.Column && instead.Same(was.Value, a.Value) })
		}))
	}
	if err == nil {
		_, err = s.exchange(ctx, c, nil)
	}
	if err != nil {
		s.undo(ctx, c)
		return 0, err
	}
	for v := range instead.RowsOf(stmt) { // db.Model(&photo).Updates
		if model := rowIn(v); model != nil && model != row && *model.parts().id == *c.record.parts().id {
			p, before, was := model.parts(), nowhere(), c.was
			before.take(p)
			c.was = func() { p.take(before); was() }
			p.take(c.record.parts())
			*p.updated = *c.record.parts().updated
		}
	}
	library.finish(ctx, c, end)
	end.Undone(func() { library.undo(ctx, c) })
	return 1, nil
}

// copyRow makes to a row of its own, or what a signal changes in its blocks would change from as well.
func copyRow(to, from filed) {
	if into := reflect.ValueOf(to).Elem(); together.CanCopy(into.Type()) {
		together.Copy(into, reflect.ValueOf(from).Elem())
	} else {
		into.Set(reflect.ValueOf(from).Elem())
	}
}

// prepareSave is for a statement that stores all that is in the row of c. seen is the stored one.
func (s *Store) prepareSave(ctx context.Context, db *gorm.DB, seen filed, c *change) error {
	if c.record = c.row; isPlain(c.row) {
		c.record = seen.shelf().blank()
		copyRow(c.record, seen)
		c.record.become(c.row)
	}
	// What code has read along with the old file belongs to that.
	p, old := c.record.parts(), seen.parts()
	isRead := *p.file == *old.file
	hasName, hasPoint := isRead && *p.name != *old.name, isRead && !(same(*p.x, *old.x) && same(*p.y, *old.y))
	return s.prepare(ctx, db, c, seen, hasName, hasPoint)
}

func same(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }

// prepareUpdate is for a statement that changes some columns.
func (s *Store) prepareUpdate(stmt *gorm.Statement, db *gorm.DB, seen filed, c *change, set clause.Set) error {
	c.seen, c.record, c.set = seen, c.row.shelf().blank(), set
	copyRow(c.record, seen)
	if err := c.give(stmt, set); err != nil {
		return err
	}
	hasName := slices.ContainsFunc(set, func(a clause.Assignment) bool { return a.Column.Name == c.row.shelf().name })
	hasPoint := slices.ContainsFunc(set, func(a clause.Assignment) bool { return strings.HasPrefix(a.Column.Name, "focal_point_") })
	return s.prepare(stmt.Context, db, c, c.seen, hasName, hasPoint)
}

// give puts what a statement has for some columns into the new row.
func (c *change) give(stmt *gorm.Statement, set clause.Set) error {
	model, err := instead.SchemaOf(stmt.DB, c.record)
	if err != nil {
		return err
	}
	for _, a := range set {
		f := model.LookUpField(a.Column.Name)
		if f == nil || f.PrimaryKey {
			continue
		}
		switch a.Value.(type) {
		case clause.Expression, []any:
			return fmt.Errorf("media: beside Upload, %q needs a value, and not one that the database calculates", f.DBName)
		}
		if err := f.Set(stmt.Context, reflect.ValueOf(c.record).Elem(), a.Value); err != nil {
			return err
		}
	}
	return nil
}

// prepare brings the new file of a row into the storage, and lets the project look at the row. hasName and hasPoint say that code has chosen
// a name for the file, and a focal point.
func (s *Store) prepare(ctx context.Context, db *gorm.DB, c *change, seen filed, hasName, hasPoint bool) (err error) {
	c.isNew = false
	sh, p, old := seen.shelf(), c.record.parts(), seen.parts()
	names := []string{calledBy(c.file)}
	if names[0] == "" { // then a document is what code calls it, or what it was
		names = append(names, *old.file)
		if hasName {
			names[0] = *p.name
		}
	}
	if c.in, err = s.receive(ctx, sh, c.file, extOf(names...)); err != nil {
		return err
	}
	if err := sh.refuses(old, c.in); err != nil {
		return err
	}
	called := *c.in.name // in its address, and not a name that somebody has chosen: see isNamedByFile
	switch {
	case hasName:
		*c.in.name = nameOnly(*p.name)
		called = *c.in.name
	case sh == documents && !isNamedByFile(old):
		*c.in.name = *old.name
		if called == "" {
			called, _, _ = strings.Cut(path.Base(*old.file), "_") // without a random suffix
		}
	case sh == documents && called == "":
		*c.in.name, called = *old.name, *old.name
	}
	if hasPoint {
		*c.in.x, *c.in.y = *p.x, *p.y
	}
	if err := s.place(ctx, db, sh, c.in, called, *p.title); err != nil {
		return err
	}
	p.take(c.in.parts)
	return s.ask(ctx, db, c.record)
}

// exchange stores a row with another file, and remembers the one that it had. What somebody else has changed since it was read stays. used is
// the former file that it gets back, or nil for a new one.
func (s *Store) exchange(ctx context.Context, c *change, used *FormerFile) (former uint, err error) {
	sh, p := c.record.shelf(), c.record.parts()
	err = rowlock.ByID(s.db.WithContext(ctx), sh.blank(), *p.id, func(tx *gorm.DB) error {
		stored := sh.blank()
		if err := lookup.First(rowlock.Reading(tx), stored, *p.id); err != nil {
			return err
		}
		if c.seen != nil {
			if err := keepOthers(tx, c, stored); err != nil {
				return err
			}
		}
		*p.deleted = *stored.parts().deleted
		if c.hadOne = *stored.parts().file != ""; c.hadOne || used != nil {
			f := FormerFile{Kind: sh.kind, ObjectID: *p.id, IsOnline: true, ReplacedAt: time.Now().UTC()}
			f.parts().take(stored.parts())
			if session := auth.SessionFrom(ctx); session != nil {
				f.ReplacedBy = session.UserID
			}
			if s.hasTrash() { // the database knows where the second copy is before there is one
				f.Kept = newPlace()
			}
			var turned []FormerFile
			if used != nil { // what is kept of that has to go
				f.Kept = used.Kept
				if err = noneOnItsWay(tx, sh, *p.id); err == nil {
					err = tx.Delete(used).Error
				}
			} else {
				turned, err = turnAround(tx, sh, []uint{*p.id}, map[string]any{"replaced_by": f.ReplacedBy, "replaced_at": f.ReplacedAt})
			}
			if err == nil && len(turned) == 0 {
				err = tx.Create(&f).Error
			} else if err == nil {
				f = turned[0]
			}
			if err != nil {
				return fmt.Errorf("media: remembering the file of %s %d: %w", sh.kind, *p.id, err)
			}
			former = f.ID
		}
		*p.updated = tx.NowFunc()
		isAsked := c.model == reflect.TypeOf(c.record).Elem()
		saved := instead.Own(tx).Session(&gorm.Session{SkipHooks: isAsked}).Model(c.record).Select("*").Omit(clause.Associations).Updates(c.record)
		if saved.Error != nil {
			return fmt.Errorf("media: saving %s: %w", sh.kind, cleancommit.ErrorOf(saved))
		}
		if c.isDone = true; c.seen == nil && c.row != nil {
			c.row.become(c.record)
		}
		return nil
	})
	return former, err
}

func noneOnItsWay(tx *gorm.DB, sh *shelf, id uint) error {
	var n int64
	if err := about(tx, sh, []uint{id}).Model(&FormerFile{}).Where("is_back").Count(&n).Error; err != nil || n == 0 {
		return err
	}
	return errOnItsWay
}

// keepOthers gives the new row what the stored one has by now, where the change has left it as it was.
func keepOthers(db *gorm.DB, c *change, stored filed) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(stored); err != nil {
		return err
	}
	record, seen, now := reflect.ValueOf(c.record).Elem(), reflect.ValueOf(c.seen).Elem(), reflect.ValueOf(stored).Elem()
	for name, f := range stmt.Schema.FieldsByDBName {
		in := func(row reflect.Value) reflect.Value { return f.ReflectValueOf(db.Statement.Context, row) }
		if !slices.Contains(stored.shelf().columns, name) && instead.Same(in(record).Interface(), in(seen).Interface()) {
			in(record).Set(in(now))
		}
	}
	return nil
}

// finish does what comes when the change is stored. When nobody knows the end of the transaction that it is a part of, the old file is put
// away later, see Settle.
func (s *Store) finish(ctx context.Context, c *change, end *instead.End) {
	if c.in == nil {
		return
	}
	c.in.release()
	if end.IsLater { // the project goes on with its struct, and may be done with the file
		if model, err := instead.SchemaOf(s.db, c.record); err == nil {
			kept, _ := end.Keep(model, reflect.ValueOf(c.record).Elem())
			c.record = kept.Addr().Interface().(filed)
		}
		c.row, c.was, c.file, c.in.src = c.record, func() {}, nil, strings.NewReader("")
	}
	end.Stored(func() {
		if end.In == nil {
			s.tidy(context.WithoutCancel(ctx), c)
		}
		hooks.Fire(end.Context(ctx), hooks.HookAfterSave, c.record)
	})
}

func (s *Store) tidy(ctx context.Context, c *change) {
	kind, id := c.record.shelf().kind, *c.record.parts().id
	if c.hadOne {
		if err := s.settle(ctx, kind, id); err != nil {
			s.logf("a former file is still online: %v", err)
		}
	}
	if c.in.thumb != nil {
		if err := s.keepThumbnail(ctx, c.record.(ImageModel).Base(), c.in.thumb); err != nil {
			s.logf("thumbnail for image %d: %v", id, err)
		}
	}
}

// here is what a column has already.
func here(column string) clause.Column {
	return clause.Column{Table: clause.CurrentTable, Name: column}
}

// guarded are the values of a Save without those of a former file. The project may have read what it stores before somebody has replaced it.
func (sh *shelf) guarded(set []clause.Assignment, file any) []clause.Assignment {
	set = slices.Clone(set)
	if file == "" || !slices.ContainsFunc(set, setsFile) {
		return set
	}
	for i, a := range set {
		if slices.Contains(sh.columns, a.Column.Name) {
			set[i].Value = gorm.Expr("CASE WHEN ? = ? OR NOT EXISTS (SELECT 1 FROM gotail_former_files AS f WHERE f.file = ? AND f.kind = ? AND f.object_id = ?) THEN ? ELSE ? END",
				here("file"), file, file, sh.kind, here("id"), a.Value, here(a.Column.Name))
		}
	}
	return set
}

func setsFile(a clause.Assignment) bool { return a.Column.Name == "file" }

// letOthersFinish waits for somebody who is just replacing a file. PostgreSQL judges by what was stored when a statement began, so one that
// has to wait itself does not find the former file.
func letOthersFinish(stmt *gorm.Statement, sh *shelf) {
	if stmt.DB.Dialector.Name() != "postgres" {
		return
	}
	if which, err := rowsFor(stmt, sh); err == nil { // else all of them are new
		var locked []int64
		_ = stmt.AddError(rowlock.Reading(which(instead.Handle(stmt))).Select("1").Scan(&locked).Error)
	}
}

// keepFile is for a plain Save. No former file may come back with it, and nothing goes into the trash bin or out of it.
func keepFile(stmt *gorm.Statement, sh *shelf, isNew bool) {
	guard := func(set []clause.Assignment, file any) []clause.Assignment {
		set = sh.guarded(set, file)
		for i, a := range set {
			if a.Column.Name == "deleted_at" {
				set[i].Value = here("deleted_at")
			}
		}
		return set
	}
	if c, ok := stmt.Clauses["ON CONFLICT"]; ok && isNew { // Save with a list
		letOthersFinish(stmt, sh)
		c.Builder = func(c clause.Clause, b clause.Builder) {
			if conflict, ok := c.Expression.(clause.OnConflict); ok {
				conflict.DoUpdates = guard(conflict.DoUpdates, clause.Column{Table: "excluded", Name: "file"})
				c.Expression = conflict
			}
			c.Builder = nil
			c.Build(b)
		}
		stmt.Clauses["ON CONFLICT"] = c
	}
	if isNew {
		return
	}
	row := rowIn(reflect.ValueOf(stmt.Dest))
	if row == nil {
		return
	}
	set := callbacks.ConvertToAssignments(stmt)
	if slices.ContainsFunc(set, setsFile) {
		letOthersFinish(stmt, sh)
	}
	set = guard(set, *row.parts().file)
	stmt.Clauses["SET"] = clause.Clause{Name: "SET", Expression: clause.Set(set), Builder: func(c clause.Clause, b clause.Builder) {
		delete(stmt.Clauses, "SET") // as GORM does with its own: the project may go on with this statement
		c.Builder = nil
		c.Build(b)
	}}
}
