package media

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/trash"
)

// InTrash reports whether the file at a storage path is in the trash, so that nobody may see it.
func InTrash(file string) bool {
	// Windows takes a backslash and capitals, too, and "trash." and "trash::$INDEX_ALLOCATION".
	clean := path.Clean("/" + strings.TrimSpace(strings.ReplaceAll(file, `\`, "/")))
	dir, _, isBelow := strings.Cut(clean[1:], "/")
	dir, _, _ = strings.Cut(dir, ":")
	return isBelow && strings.EqualFold(strings.TrimRight(dir, ". ")+"/", trash.Dir)
}

// The program can end at any moment, so a file moves in three steps: it gets a second copy, then the database says which of the two is
// right, and then settle deletes the other one. Whatever goes wrong, the next FinishDeleting finds both. An entry knows where they
// are: File is the copy in the trash, and the path in its row is where visitors find the file. While nothing is deleted yet, and after
// something was restored, the copy in the trash has an entry of the kind trash.File.

// discard deletes the row of model and its file, which the trash keeps if there is one.
func (s *Store) discard(ctx context.Context, model any, e trash.Entry) error {
	release, err := s.turn(ctx, &e)
	if err != nil {
		return err
	}
	defer release()
	for err = errReplaced; errors.Is(err, errReplaced); {
		err = s.discardNow(ctx, model, e)
	}
	return err
}

var errReplaced = errors.New("somebody has replaced the file meanwhile")

func (s *Store) discardNow(ctx context.Context, model any, e trash.Entry) error {
	db := s.db.WithContext(ctx)
	var file string
	if err := db.Model(model).Select("file").Where("id = ?", e.ObjectID).Scan(&file).Error; err != nil {
		return err
	}
	var err error
	if s.hasTrash && file != "" { // or there is no such row any more
		if err = s.copyToTrash(ctx, file, &e); err != nil {
			err = cmp.Or(lookup.First(db, model, e.ObjectID), err) // another server may have been faster
		}
	}
	if err == nil {
		err = rowlock.ByID(db, model, e.ObjectID, func(tx *gorm.DB) error {
			var n int64
			if err := tx.Model(model).Where("id = ? AND file <> ?", e.ObjectID, file).Count(&n).Error; err != nil || n > 0 {
				return cmp.Or(err, errReplaced)
			}
			return trash.Discard(ctx, tx, model, &e, s.hasTrash)
		})
	}
	if e.File != "" {
		if _, err := s.settle(context.WithoutCancel(ctx), e.ID, true); err != nil { // also when the request is over
			s.logf("deleting %s %d: %v", e.Kind, e.ObjectID, err)
		}
	} else if err == nil && !s.hasTrash {
		s.deleteFile(ctx, dirOf(e.Kind), file)
		if err := s.forgetAll(context.WithoutCancel(ctx), &e); err != nil {
			s.logf("deleting the former files of %s %d: %v", e.Kind, e.ObjectID, err)
		}
	}
	if err != nil {
		return fmt.Errorf("media: deleting %s %d: %w", e.Kind, e.ObjectID, err)
	}
	return nil
}

// copyToTrash gives e the ID and the file of a new copy, unless there is no such file any more.
func (s *Store) copyToTrash(ctx context.Context, file string, e *trash.Entry) error {
	if there, err := s.storage.Exists(ctx, file); err != nil || !there {
		return err
	}
	to := trash.Dir + strings.ToLower(rand.Text()) + path.Ext(file)
	copied := trash.Entry{Kind: trash.File, ObjectID: e.ObjectID, File: to, DeletedAt: time.Now().UTC()}
	if err := s.db.WithContext(ctx).Create(&copied).Error; err != nil {
		return err
	}
	e.ID, e.File = copied.ID, to
	return s.copyFile(ctx, file, to)
}

func dirOf(kind string) string { return shelfOf(kind).dir }

// forgetAll deletes the former files of what e has deleted for good. Whoever calls it has the turn of e.
func (s *Store) forgetAll(ctx context.Context, e *trash.Entry) error {
	var former []uint
	if err := s.db.WithContext(ctx).Model(&FormerFile{}).Where("kind = ? AND object_id = ?", e.Kind, e.ObjectID).Pluck("id", &former).Error; err != nil {
		return err
	}
	var failed []error
	for _, id := range former {
		failed = append(failed, s.forgetFormer(ctx, id))
	}
	return errors.Join(failed...)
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

// turn waits until nobody else in this program moves the file of the same image or document.
func (s *Store) turn(ctx context.Context, e *trash.Entry) (release func(), err error) {
	return s.busy.wait(ctx, fmt.Sprintf("the file of %s %d", e.Kind, e.ObjectID))
}

// locked runs fn with an entry as it is now, and no other server changes it meanwhile. With SQLite there is only one, and a
// transaction would keep everybody from saving anything while a storage copies the file.
func (s *Store) locked(ctx context.Context, trashed uint, fn func(db *gorm.DB, e *trash.Entry) error) error {
	return lockedRow(s.db.WithContext(ctx), trashed, fn)
}

func lockedRow[T any](db *gorm.DB, id uint, fn func(db *gorm.DB, row *T) error) error {
	do := func(db *gorm.DB) error {
		row := new(T)
		if err := lookup.First(db, row, id); err != nil {
			return err
		}
		return fn(db, row)
	}
	if db.Dialector.Name() == "postgres" {
		return rowlock.ByID(db, new(T), id, do)
	}
	return do(db)
}

// settle deletes the one of the two copies that is not right, as the database has it now. It reports whether visitors found that one.
func (s *Store) settle(ctx context.Context, trashed uint, isSame bool) (wasOnline bool, err error) {
	err = s.locked(ctx, trashed, func(db *gorm.DB, e *trash.Entry) error {
		if e.Kind != trash.File {
			wasOnline, err = s.hide(ctx, db, e, isSame)
			return err
		}
		if err := s.storage.Delete(ctx, e.File); err != nil {
			return err
		}
		return db.Delete(e).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil // another server was faster
	}
	return wasOnline, err
}

// hide deletes the file where visitors find it, if the trash has the same one. It reports whether it was there. isSame says that the
// two need not be compared, which may take long.
func (s *Store) hide(ctx context.Context, db *gorm.DB, e *trash.Entry, isSame bool) (wasOnline bool, err error) {
	if e.File == "" { // it was lost already when the rest was deleted
		return false, nil
	}
	file := e.Data[0].Text(0, "file")
	for _, path := range []string{file, e.File} {
		if there, err := s.storage.Exists(ctx, path); err != nil || !there {
			return false, err
		}
	}
	if isShared, err := isNamed(db, dirOf(e.Kind), file); err != nil || isShared {
		return false, err // code of the project has made two rows for it
	}
	if !isSame {
		if isSame, err = s.isStartOf(ctx, file, e.File); err != nil || !isSame {
			return false, err // code of the project has put another file there
		}
	}
	return true, s.storage.Delete(ctx, file)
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

// FinishDeleting does what is left to do after the program has ended while something was deleted or restored, or after a storage has
// failed: what is in the trash bin goes offline, and the copies of a picture that is gone are deleted. It returns how many files were
// still online. GoTail calls it, applications never do.
func (s *Store) FinishDeleting(ctx context.Context) (n int64, err error) {
	var entries []trash.Entry
	// A copy that is less than an hour old may be one that somebody is making.
	unsettled := s.db.WithContext(ctx).Where("kind = ? AND deleted_at < ?", trash.File, time.Now().UTC().Add(-time.Hour)).
		Or("kind IN ? AND file <> ''", []string{trash.Image, trash.Document})
	if err := unsettled.Omit("belongings", "referrers").Order("id DESC").Find(&entries).Error; err != nil {
		return 0, err
	}
	var failed []error
	for _, e := range entries {
		if e.Kind != trash.File {
			if there, err := s.storage.Exists(ctx, e.Data[0].Text(0, "file")); err == nil && !there {
				continue // as it should be
			}
		}
		release, err := s.turn(ctx, &e)
		if err != nil {
			return n, err
		}
		wasOnline, err := s.settle(ctx, e.ID, false)
		if release(); wasOnline {
			n++
		}
		if err != nil {
			failed = append(failed, err)
		}
		if len(failed) == 10 { // the storage does not answer
			break
		}
	}
	copies, err := s.deleteCopies(ctx)
	return n + copies, errors.Join(append(failed, err, s.finishFormer(ctx))...)
}

// DeleteTrashed deletes the file of an entry of the trash bin for good. GoTail calls it, applications never do.
func (s *Store) DeleteTrashed(ctx context.Context, trashed uint) error {
	e, err := trash.Find(s.db.WithContext(ctx), trashed)
	if err != nil {
		return err
	}
	release, err := s.turn(ctx, e)
	if err != nil {
		return err
	}
	defer release()
	if err := s.locked(ctx, trashed, func(db *gorm.DB, e *trash.Entry) error {
		if _, err := s.hide(ctx, db, e, false); err != nil {
			return err
		}
		return s.storage.Delete(ctx, e.File)
	}); err != nil {
		return err
	}
	return s.forgetAll(ctx, e)
}

// Restore brings an image or a document back from the trash bin, under its old ID. trashed is the ID
// of the entry there. The file gets another name if a new one has the old name.
func (s *Store) Restore(ctx context.Context, trashed uint) error {
	db := s.db.WithContext(ctx)
	e, err := trash.Find(db, trashed)
	if err != nil {
		return err
	}
	var model interface{ TableName() string } // the project may have another one by now
	switch e.Kind {
	case trash.Image:
		model = NewImage()
	case trash.Document:
		model = NewDocument()
	default:
		return gorm.ErrRecordNotFound
	}
	if err := s.putBack(ctx, e, model); err != nil {
		return err
	}
	if err := db.Where("id = ?", e.ObjectID).Take(model).Error; err != nil {
		return err
	}
	hooks.Fire(ctx, hooks.HookAfterSave, model)
	return nil
}

func (s *Store) putBack(ctx context.Context, e *trash.Entry, model interface{ TableName() string }) error {
	release, err := s.turn(ctx, e)
	if err != nil {
		return err
	}
	defer release()
	if e.Kind == trash.Image {
		if _, err := s.deleteCopies(ctx, e.ObjectID); err != nil { // their files may be gone, see Delete
			return err
		}
	}
	if e.File != "" {
		leave, err := s.findPlace(ctx, e.ID)
		if err != nil {
			return err
		}
		defer leave()
	}
	left := trash.Entry{Kind: trash.File, ObjectID: e.ObjectID, File: e.File, DeletedAt: time.Now().UTC()} // the copy in the trash
	err = s.locked(ctx, e.ID, func(db *gorm.DB, e *trash.Entry) error {
		if e.File != "" {
			if there, err := s.storage.Exists(ctx, e.File); err != nil {
				return err
			} else if !there {
				return refusal.New("This cannot be restored: its file is gone.")
			}
			if err := s.copyFile(ctx, e.File, e.Data[0].Text(0, "file")); err != nil {
				return err
			}
		}
		return db.Transaction(func(tx *gorm.DB) error {
			e, err := trash.Take(tx, e.ID)
			if err != nil {
				return err
			}
			row := e.Data[0]
			row.Name = model.TableName()
			if err := e.PutBack(tx, e.Kind, trash.Own{Table: row, Model: model}); err != nil || e.File == "" {
				return err
			}
			return tx.Create(&left).Error
		})
	})
	unsettled := left.ID
	if err != nil {
		unsettled = e.ID
	}
	if _, err := s.settle(context.WithoutCancel(ctx), unsettled, false); err != nil {
		s.logf("restoring %s %d: %v", e.Kind, e.ObjectID, err)
	}
	return err
}

// findPlace lets an entry know where its file will be, before the file is there. That is a new place if something else is at the old
// one by now. It stays free until leave.
func (s *Store) findPlace(ctx context.Context, trashed uint) (leave func(), err error) {
	err = s.locked(ctx, trashed, func(db *gorm.DB, e *trash.Entry) error {
		if _, err := s.hide(ctx, db, e, false); err != nil {
			return err
		}
		file := e.Data[0].Text(0, "file")
		free, release, err := s.freeName(ctx, db, path.Dir(file), path.Base(file), trashed)
		if err != nil {
			return err
		}
		if leave = release; free == file {
			return nil
		}
		return errors.Join(e.Data[0].Set(0, "file", free), db.Model(e).Select("Data").Updates(e).Error)
	})
	if err != nil && leave != nil {
		leave()
	}
	return leave, err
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
