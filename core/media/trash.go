package media

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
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

// discard deletes the row of model and its file in dir, which the trash keeps if there is one. also
// deletes what belongs to it.
func (s *Store) discard(ctx context.Context, model any, dir string, e trash.Entry, also func(tx *gorm.DB) error) error {
	file := e.File
	e.File = ""
	if s.hasTrash {
		var err error
		if e.File, err = s.copyToTrash(ctx, file); err != nil {
			return cmp.Or(lookup.First(s.db.WithContext(ctx), model, e.ObjectID), err) // somebody else may have been faster
		}
	}
	err := rowlock.ByID(s.db.WithContext(ctx), model, e.ObjectID, func(tx *gorm.DB) error {
		kept, err := trash.Read(tx.Model(model).Where("id = ?", e.ObjectID))
		if err != nil {
			return err
		}
		if len(kept.Rows) == 0 {
			return gorm.ErrRecordNotFound // somebody else was faster
		}
		e.Data = []trash.Table{kept}
		if err := trash.Put(ctx, tx, &e, s.hasTrash); err != nil {
			return err
		}
		row := tx.Where("id = ?", e.ObjectID)
		if s.hasTrash {
			row = row.Unscoped() // a model may have a DeletedAt of its own
		}
		if err := row.Delete(model).Error; err != nil {
			return err
		}
		return also(tx)
	})
	if err != nil {
		s.deleteTrashed(ctx, e.File)
		return fmt.Errorf("media: deleting %s %d: %w", e.Kind, e.ObjectID, err)
	}
	s.deleteFile(ctx, dir, file)
	return nil
}

// copyToTrash returns where the copy is, or "" when there is no such file any more.
func (s *Store) copyToTrash(ctx context.Context, file string) (string, error) {
	if there, err := s.storage.Exists(ctx, file); err != nil || !there {
		return "", err
	}
	src, err := s.storage.Get(ctx, file)
	if err != nil {
		return "", err
	}
	defer src.Close()
	to := trash.Dir + strings.ToLower(rand.Text()) + path.Ext(file)
	if err := s.storage.Save(ctx, to, src); err != nil {
		s.deleteTrashed(ctx, to)
		return "", fmt.Errorf("media: moving %s to the trash bin: %w", file, err)
	}
	return to, nil
}

func (s *Store) deleteTrashed(ctx context.Context, file string) {
	if file == "" {
		return
	}
	if err := s.storage.Delete(context.WithoutCancel(ctx), file); err != nil {
		s.logf("removing %s: %v", file, err)
	}
}

// Restore brings an image or a document back from the trash bin, under its old ID. trashed is the ID
// of the entry there. The file gets another name if a new one has the old name.
func (s *Store) Restore(ctx context.Context, trashed uint) error {
	db := s.db.WithContext(ctx)
	e, err := trash.Find(db, trashed)
	if err != nil {
		return err
	}
	row := e.Data[0]
	var model any
	switch e.Kind { // the project may have another model by now
	case trash.Image:
		model, row.Name = NewImage(), ImageTable()
	case trash.Document:
		model, row.Name = NewDocument(), DocumentTable()
	default:
		return gorm.ErrRecordNotFound
	}
	file, dir := row.Text(0, "file"), ""
	if e.File != "" {
		data, err := s.readFile(ctx, e.File)
		if _, gone := trash.Find(db, trashed); err != nil && gone != nil {
			return gone // somebody else was faster
		}
		if err != nil {
			return fmt.Errorf("media: restoring %s %d: %w", e.Kind, e.ObjectID, err)
		}
		dir = path.Dir(file)
		to, release, err := s.saveNew(ctx, dir, path.Base(file), data)
		if err != nil {
			return err
		}
		defer release()
		if err := row.Set(0, "file", to); err != nil {
			return err
		}
		file = to
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, err := trash.Take(tx, trashed); err != nil {
			return err
		}
		if err := row.Write(tx, model, e.Kind); err != nil {
			return err
		}
		e.WriteBelongings(tx)
		return nil
	})
	if err != nil {
		if e.File != "" {
			s.deleteFile(ctx, dir, file)
		}
		return err
	}
	s.deleteTrashed(ctx, e.File)
	if err := db.Where("id = ?", e.ObjectID).Take(model).Error; err != nil {
		return err
	}
	hooks.Fire(ctx, hooks.HookAfterSave, model)
	return nil
}

func (s *Store) readFile(ctx context.Context, file string) ([]byte, error) {
	src, err := s.storage.Get(ctx, file)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(src)
	if err := errors.Join(err, src.Close()); err != nil {
		return nil, fmt.Errorf("media: reading %s: %w", file, err)
	}
	return data, nil
}
