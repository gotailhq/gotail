package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/trash"
	"gotail.org/internal/unique"
)

// InTrash reports whether the file at a storage path is in the trash, so that nobody may see it.
func InTrash(file string) bool {
	// Windows takes a backslash and capitals, too, and "trash." and "trash::$INDEX_ALLOCATION".
	clean := path.Clean("/" + strings.TrimSpace(strings.ReplaceAll(file, `\`, "/")))
	dir, _, isBelow := strings.Cut(clean[1:], "/")
	dir, _, _ = strings.Cut(dir, ":")
	return isBelow && strings.EqualFold(strings.TrimRight(dir, ". ")+"/", trash.Dir)
}

// An image or a document stays in its table while it is in the trash bin. Its file is a former one as long, see former.go: the statement
// that deletes the row or brings it back says so in the database, and then the file follows.

// deleting is for Delete, which GORM would do for the row alone.
type deleting struct{ instead.Clause }

func (fileHook) DeleteClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{deleting{}}
}

func (deleting) ModifyStatement(stmt *gorm.Statement) {
	if !takesPart(stmt) {
		return
	}
	if library, sh, isOurs := shelfFor(stmt); isOurs {
		instead.Do(stmt, func(db *gorm.DB, end *instead.End) (int64, error) {
			return library.or(db).remove(stmt, sh, library, end)
		})
	}
}

// or is the library with another handle, also in a program without one: the files follow in the program that has them.
func (s *Store) or(db *gorm.DB) *Store {
	if s == nil {
		return &Store{db, &shared{}}
	}
	return s.on(db)
}

// rowsFor finds the rows that a statement is about. They have an order, or two statements that lock the same ones could wait for each other.
func rowsFor(stmt *gorm.Statement, sh *shelf) (which func(db *gorm.DB) *gorm.DB, err error) {
	about, err := instead.About(stmt)
	return func(db *gorm.DB) *gorm.DB {
		if stmt.Unscoped {
			db = db.Unscoped()
		}
		db = about(db).Model(sh.blank())
		if _, hasOrder := stmt.Clauses["ORDER BY"]; hasOrder {
			return db
		}
		return db.Order("id")
	}, err
}

// locking runs fn with some rows, which nobody else changes meanwhile.
func (s *Store) locking(stmt *gorm.Statement, sh *shelf, which func(db *gorm.DB) *gorm.DB, fn func(tx *gorm.DB, rows []filed) error) error {
	return rowlock.Transaction(s.db.WithContext(stmt.Context), which, "title", func(tx *gorm.DB) error {
		rows, err := sh.find(rowlock.Reading(which(tx)))
		if err != nil || len(rows) == 0 {
			return err
		}
		return fn(tx, rows)
	})
}

func (sh *shelf) find(which *gorm.DB) ([]filed, error) {
	found := reflect.New(reflect.SliceOf(reflect.TypeOf(sh.blank())))
	err := which.Find(found.Interface()).Error
	rows := make([]filed, found.Elem().Len())
	for i := range rows {
		rows[i] = found.Elem().Index(i).Interface().(filed)
	}
	return rows, err
}

func idsOf(rows []filed) []uint {
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = *row.parts().id
	}
	return ids
}

const atOnce = 1000 // a statement holds a limited number of values

// remove puts rows into the trash bin, or deletes them for good when the statement is Unscoped or there is no trash bin.
func (s *Store) remove(stmt *gorm.Statement, sh *shelf, library *Store, end *instead.End) (int64, error) {
	ctx, isForGood := stmt.Context, stmt.Unscoped || !s.hasTrash()
	at := gorm.DeletedAt{Time: time.Now(), Valid: true}
	which, err := rowsFor(stmt, sh)
	if err != nil {
		return 0, err
	}
	var ids []uint
	var gone []filed // those that were not in the trash bin already
	err = s.locking(stmt, sh, which, func(tx *gorm.DB, rows []filed) error {
		ids = idsOf(rows)
		gone = slices.DeleteFunc(rows, func(row filed) bool { return row.parts().deleted.Valid })
		if err := noteGone(ctx, tx, sh, gone, at, isForGood); err != nil {
			return err
		}
		for some := range slices.Chunk(ids, atOnce) {
			var err error
			if !isForGood {
				err = tx.Exec("UPDATE ? SET deleted_at = ? WHERE id IN ?", sh.table(), at, some).Error
			} else if err = tx.Exec("DELETE FROM ? WHERE id IN ?", sh.table(), some).Error; err == nil && len(gone) < len(ids) {
				err = about(tx, sh, some).Delete(&trash.Entry{}).Error
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("media: deleting: %w", err)
	}
	if !isForGood {
		for _, row := range gone {
			*row.parts().deleted = at
		}
		for v := range instead.RowsOf(stmt) { // db.Delete(&photo) fills it in with GORM alone, too
			if row := rowIn(v); row != nil && slices.Contains(ids, *row.parts().id) {
				*row.parts().deleted = at
			}
		}
	}
	end.Stored(func() {
		if end.In == nil && library != nil {
			library.follow(context.WithoutCancel(ctx), sh, ids, isForGood)
		}
		ctx = hooks.Many(end.Context(ctx))
		for _, row := range gone {
			hooks.Fire(ctx, hooks.HookAfterDelete, row)
		}
	})
	return int64(len(ids)), nil
}

// about is for the entries of the trash bin and the former files.
func about(db *gorm.DB, sh *shelf, ids []uint) *gorm.DB {
	return db.Where("kind = ? AND object_id IN ?", sh.kind, ids)
}

// noteGone lists what is deleted now in the trash bin, and lets its files go there, or away.
func noteGone(ctx context.Context, tx *gorm.DB, sh *shelf, gone []filed, at gorm.DeletedAt, isForGood bool) error {
	isKnown := map[uint]bool{}
	for some := range slices.Chunk(idsOf(gone), atOnce) {
		turned, err := turnAround(tx, sh, some, map[string]any{"is_deleted": !isForGood})
		if err != nil {
			return err
		}
		for _, f := range turned {
			isKnown[f.ObjectID] = true
		}
	}
	var entries []*trash.Entry
	var files []FormerFile
	for _, row := range gone {
		p := row.parts()
		f := FormerFile{Kind: sh.kind, ObjectID: *p.id, IsOnline: true, IsDeleted: !isForGood, ReplacedAt: at.Time.UTC()}
		if f.parts().take(p); !isForGood {
			f.Kept = newPlace()
			entries = append(entries, &trash.Entry{Kind: sh.kind, ObjectID: *p.id, Title: *p.title, DeletedAt: at.Time.UTC()})
		}
		if f.File != "" && !isKnown[f.ObjectID] {
			files = append(files, f)
		}
	}
	if len(files) > 0 {
		if err := tx.CreateInBatches(files, 100).Error; err != nil {
			return err
		}
	}
	if len(entries) == 0 {
		return nil
	}
	return trash.Put(ctx, tx, entries...)
}

// turnAround is for files that were in the trash bin a moment ago and are still on their way back. They stay former ones, with some values
// that are new. It returns them.
func turnAround(tx *gorm.DB, sh *shelf, ids []uint, values map[string]any) (turned []FormerFile, err error) {
	values["is_back"] = false
	err = about(tx, sh, ids).Model(&turned).Clauses(clause.Returning{}).Where("is_back").UpdateColumns(values).Error
	return turned, err
}

func newPlace() string { return trash.Dir + strings.ToLower(rand.Text()) }

// follow lets the files go where the database says after a statement. What fails is tried again later, see Settle.
func (s *Store) follow(ctx context.Context, sh *shelf, ids []uint, isForGood bool) {
	for some := range slices.Chunk(ids, atOnce) {
		var err error
		if isForGood {
			err = s.eachFormer(ctx, about(s.db, sh, some), s.forgetFormer)
			if sh == images {
				err = errors.Join(err, s.deleteCopies(ctx, some...))
			}
		} else {
			err = s.settle(ctx, sh.kind, some...)
		}
		if err != nil {
			s.logf("a file does not follow yet: %v", err)
		}
	}
}

// IsPlain reports whether GORM does a Create or an Update itself: without a new file, and when nothing comes back from the trash bin.
func IsPlain(stmt *gorm.Statement, isNew bool) bool {
	if isNew {
		files, err := newFiles(stmt)
		return err == nil && files == nil
	}
	// newFile may put another Dest into the statement.
	files, err := newFile(&gorm.Statement{DB: stmt.DB, Schema: stmt.Schema, Dest: stmt.Dest, Selects: stmt.Selects, Omits: stmt.Omits})
	return err == nil && files == nil && !restores(stmt)
}

// restores reports whether an Update, or a Save, empties deleted_at with Unscoped.
func restores(stmt *gorm.Statement) bool {
	if !stmt.Unscoped {
		return false
	}
	if at, isSet := deletedAtIn(stmt); isSet {
		return instead.IsNothing(at)
	}
	row := rowIn(reflect.ValueOf(stmt.Dest))
	return row != nil && !row.parts().deleted.Valid && len(stmt.Selects) > 0 && takes(stmt, "DeletedAt", "deleted_at")
}

// deletedAtIn is what an Update with a map has for deleted_at.
func deletedAtIn(stmt *gorm.Statement) (at any, isSet bool) {
	values, _ := stmt.Dest.(map[string]any)
	if to, ok := stmt.Dest.(*map[string]any); ok && to != nil {
		values = *to
	}
	for name, v := range values {
		if (strings.EqualFold(name, "deleted_at") || name == "DeletedAt") && takes(stmt, "DeletedAt", "deleted_at") {
			return v, true
		}
	}
	return nil, false
}

// restore is for a statement that empties deleted_at, and maybe changes more than that.
func (s *Store) restore(stmt *gorm.Statement, sh *shelf, library *Store, end *instead.End) (n int64, err error) {
	set := callbacks.ConvertToAssignments(stmt) // It also tells the model, and says in the conditions which row a Save is about.
	if row := rowIn(reflect.ValueOf(stmt.Dest)); row != nil {
		set = sh.guarded(set, *row.parts().file)
	}
	ctx := stmt.Context
	which, err := rowsFor(stmt, sh)
	if err == nil && library != nil {
		err = library.hasKept(ctx, which(reading(stmt, library)).Where("deleted_at IS NOT NULL").Select("id"), sh)
	}
	if err != nil {
		return 0, err
	}
	var ids []uint
	var back []filed
	err = s.locking(stmt, sh, which, func(tx *gorm.DB, rows []filed) error {
		n = int64(len(rows))
		for _, row := range rows {
			if p := row.parts(); p.deleted.Valid {
				if err := checkUnique(tx, row); err != nil { // somebody else may have a value by now
					return err
				}
				ids = append(ids, *p.id)
			}
		}
		for some := range slices.Chunk(ids, atOnce) {
			onTheWay := map[string]any{"is_deleted": false, "is_back": true}
			if err := errors.Join(about(tx, sh, some).Model(&FormerFile{}).Where("is_deleted").UpdateColumns(onTheWay).Error,
				about(tx, sh, some).Delete(&trash.Entry{}).Error); err != nil {
				return err
			}
		}
		for some := range slices.Chunk(idsOf(rows), atOnce) {
			own := tx.Session(&gorm.Session{SkipHooks: true}).Unscoped().Model(sh.blank()).Where("id IN ?", some)
			if err := own.Clauses(set).Updates(map[string]any{}).Error; err != nil {
				return err
			}
		}
		for some := range slices.Chunk(ids, atOnce) {
			found, err := sh.find(tx.Where("id IN ?", some).Order("id"))
			if err != nil {
				return err
			}
			back = append(back, found...)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	end.Stored(func() {
		if end.In == nil && library != nil {
			library.follow(context.WithoutCancel(ctx), sh, ids, false)
		}
		ctx = hooks.Many(end.Context(ctx))
		for _, row := range back {
			hooks.Fire(ctx, hooks.HookAfterSave, row)
		}
	})
	return n, nil
}

// hasKept refuses to bring something back whose file is gone. ids selects those that are in the trash bin.
func (s *Store) hasKept(ctx context.Context, ids *gorm.DB, sh *shelf) error {
	var kept []FormerFile
	files := ids.Session(&gorm.Session{NewDB: true}).Model(&FormerFile{}).Where("kind = ? AND is_deleted AND is_kept AND NOT is_online AND object_id IN (?)", sh.kind, ids)
	if err := files.Select("file", "kept").Find(&kept).Error; err != nil {
		return err
	}
	for _, f := range kept {
		isThere, err := s.storage.Exists(ctx, f.Kept)
		if err == nil && !isThere {
			isThere, err = s.isWhereItWas(ctx, &f)
		}
		if err != nil {
			return err
		} else if !isThere {
			return refusal.New("This cannot be restored: its file is gone.")
		}
	}
	return nil
}

// refusesByHand is about statements that set deleted_at, or save something that is in the trash bin: its file would not follow.
func refusesByHand(stmt *gorm.Statement, sh *shelf, library *Store, isNew bool) error {
	const byHand = "media: GoTail sets deleted_at itself: call Delete, or Unscoped with nil to bring something back"
	if at, isSet := deletedAtIn(stmt); isSet && !instead.IsNothing(at) {
		return errors.New(byHand)
	}
	if !isNew {
		return nil
	}
	var ids []uint
	for v := range instead.RowsOf(stmt) {
		row := rowIn(v)
		if row == nil {
			continue
		}
		if row.parts().deleted.Valid {
			return errors.New(byHand)
		}
		if id := *row.parts().id; id != 0 {
			ids = append(ids, id)
		}
	}
	if conflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict); len(ids) == 0 || !conflict.UpdateAll && len(conflict.DoUpdates) == 0 {
		return nil
	}
	db := reading(stmt, library).Unscoped().Session(&gorm.Session{})
	for some := range slices.Chunk(ids, atOnce) {
		var titles []string
		if err := db.Model(sh.blank()).Where("id IN ? AND deleted_at IS NOT NULL", some).Limit(1).Pluck("title", &titles).Error; err != nil {
			return err
		}
		for _, title := range titles {
			return errInTrash(title)
		}
	}
	return nil
}

func errInTrash(title string) error {
	return fmt.Errorf("media: “%s” is in the trash bin: set deleted_at to nil to bring it back", title)
}

// checkUnique refuses a value that another image or document has, and says so when that is in the trash bin.
func checkUnique(db *gorm.DB, record filed) error {
	return unique.Check(db, record, record.shelf().kind, func(id uint) (title string) {
		_ = db.Session(&gorm.Session{}).Unscoped().Model(record.shelf().blank()).Select("title").Where("id = ? AND deleted_at IS NOT NULL", id).Scan(&title)
		return title
	})
}

// Delete puts an image into the trash bin, or deletes it right away when Config.DisableTrash is set. db.Delete(&photo) does the same.
func (s *Store) Delete(ctx context.Context, id uint) error { return s.delete(ctx, images, id) }

// DeleteDocument is Delete for a document.
func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	return s.delete(ctx, documents, id)
}

func (s *Store) delete(ctx context.Context, sh *shelf, id uint) error {
	db, record := s.db.WithContext(ctx), sh.blank()
	if err := lookup.First(db, record, id); err != nil {
		return err
	}
	return oneRow(db.Delete(record))
}

// oneRow says of a statement that is over whether it has found its row. Somebody else may have been faster.
func oneRow(done *gorm.DB) error {
	if done.Error == nil && done.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return cleancommit.ErrorOf(done)
}

// Restore brings an image or a document back from the trash bin, under its old ID. trashed is the ID
// of the entry there. The file gets another name if a new one has the old name.
func (s *Store) Restore(ctx context.Context, trashed uint) error {
	e, err := s.entry(ctx, trashed)
	if err != nil {
		return err
	}
	return oneRow(s.trashed(ctx, e.ObjectID).Model(shelfOf(e.Kind).blank()).UpdateColumn("deleted_at", nil))
}

// DeleteTrashed deletes for good what some entries of the trash bin are about, all of the same kind. It returns how many of the entries were
// still there. GoTail calls it, applications never do.
func (s *Store) DeleteTrashed(ctx context.Context, kind string, trashed []uint) (n int64, err error) {
	entries := s.db.WithContext(ctx).Model(&trash.Entry{}).Where("kind = ? AND id IN ?", kind, trashed).Session(&gorm.Session{})
	done := s.trashed(ctx, entries.Select("object_id")).Delete(shelfOf(kind).blank())
	if done.Error != nil {
		return 0, done.Error
	}
	left := entries.Delete(&trash.Entry{}) // without a row, because the project has a model with another table now
	return done.RowsAffected + left.RowsAffected, left.Error
}

func (s *Store) entry(ctx context.Context, trashed uint) (*trash.Entry, error) {
	e, err := trash.Find(s.db.WithContext(ctx), trashed)
	if err == nil && e.Kind != trash.Image && e.Kind != trash.Document {
		err = gorm.ErrRecordNotFound
	}
	return e, err
}

// trashed finds the rows with these IDs that are in the trash bin. It does without the methods of the project's model, such as BeforeDelete:
// GORM has called them when it was deleted.
func (s *Store) trashed(ctx context.Context, ids any) *gorm.DB {
	return s.db.Session(&gorm.Session{Context: ctx, SkipHooks: true}).Unscoped().Where("id IN (?) AND deleted_at IS NOT NULL", ids)
}

// FinishDeleting looks once a day for what is left to do after the program has ended in the middle of something. GoTail calls it,
// applications never do.
func (s *Store) FinishDeleting(ctx context.Context) error {
	return errors.Join(s.deleteCopies(ctx), s.finishFormer(ctx))
}

// turn waits until nobody else in this program moves the file of the same image or document.
func (s *Store) turn(ctx context.Context, kind string, id uint) (release func(), err error) {
	return s.busy.wait(ctx, fmt.Sprintf("the file of %s %d", kind, id))
}

// lockedRow runs fn with a former file as it is now, and no other program moves it meanwhile, such as an import beside the site. In SQLite
// nobody else can save anything as long. On a disk that takes no time, because a file only gets a second name. Another storage would copy
// it, so there only the turns of this program help.
func (s *Store) lockedRow(ctx context.Context, id uint, fn func(db *gorm.DB, f *FormerFile) error) error {
	do := func(db *gorm.DB) error {
		f := new(FormerFile)
		if err := lookup.First(db, f, id); err != nil {
			return err
		}
		return fn(db, f)
	}
	db := s.db.WithContext(ctx)
	if _, isDisk := s.storage.(*LocalBackend); isDisk || db.Dialector.Name() == "postgres" {
		return rowlock.ByID(db, &FormerFile{}, id, do)
	}
	return do(db)
}

// copyFile needs no room on the disk: people delete pictures because it is full.
func (s *Store) copyFile(ctx context.Context, from, to string) error {
	if disk, isDisk := s.storage.(*LocalBackend); isDisk {
		if err := disk.link(from, to); err == nil || errors.Is(err, fs.ErrExist) { // writing to a link would empty both
			return err
		}
	}
	src, err := s.storage.Get(ctx, from)
	if err != nil {
		return err
	}
	err = s.storage.Save(ctx, to, src)
	if err := errors.Join(err, src.Close()); err != nil {
		return fmt.Errorf("media: copying %s to %s: %w", from, to, err)
	}
	return nil
}

// isStartOf reports whether a file has the beginning of another one, or all of it. It is not whole when the program has ended while
// a storage was writing it.
func (s *Store) isStartOf(ctx context.Context, file, other string) (bool, error) {
	one, err := s.storage.Get(ctx, file)
	if err != nil {
		return false, err
	}
	defer one.Close()
	two, err := s.storage.Get(ctx, other)
	if err != nil {
		return false, err
	}
	defer two.Close()
	a, b := sha256.New(), sha256.New() // both may be too large for the memory
	n, errOne := io.Copy(a, one)
	_, errTwo := io.CopyN(b, two, n)
	if errTwo == io.EOF { // the other one is shorter
		return false, errOne
	}
	return bytes.Equal(a.Sum(nil), b.Sum(nil)), errors.Join(errOne, errTwo)
}

// readFile gives up when ctx is done. A disk in the network does not look at ctx, and may come back in an hour.
func (s *Store) readFile(ctx context.Context, file string) ([]byte, error) {
	type answer struct {
		data []byte
		err  error
	}
	came := make(chan answer, 1)
	go func() {
		var a answer
		defer func() { came <- a }()
		defer caught(&a.err) // in what the storage gives to read
		a.data, a.err = s.readAll(ctx, file)
	}()
	select {
	case a := <-came:
		return a.data, a.err
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

func (s *Store) readAll(ctx context.Context, file string) ([]byte, error) {
	src, err := s.storage.Get(ctx, file)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer // ReadAll takes several times the size of a file while it grows
	if f, ok := src.(interface{ Stat() (fs.FileInfo, error) }); ok {
		if info, err := f.Stat(); err == nil {
			data.Grow(int(info.Size()) + bytes.MinRead)
		}
	}
	_, err = data.ReadFrom(src)
	if err := errors.Join(err, src.Close()); err != nil {
		return nil, fmt.Errorf("media: reading %s: %w", file, err)
	}
	return data.Bytes(), nil
}
