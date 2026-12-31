package media

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/trash"
)

// FormerFile is a file that an image or a document had until somebody has replaced it. Its address stays taken, and leads to the file of
// today. The file itself is kept for a while, where no visitor finds it, and can be used again.
type FormerFile struct {
	ID       uint   `gorm:"primarykey"`
	File     string `gorm:"not null;index"`                                           // its address
	Kind     string `gorm:"not null;index:idx_gotail_former_files_object,priority:1"` // trash.Image or trash.Document
	ObjectID uint   `gorm:"not null;index:idx_gotail_former_files_object,priority:2"`

	Kept     string `gorm:"not null;default:''"`    // where it is now, below trash.Dir
	IsKept   bool   `gorm:"not null;default:false"` // it is there, and complete
	IsOnline bool   `gorm:"not null;default:false"` // it may still be at its address, and has to be put away

	Width            int
	Height           int
	FileSize         int64
	MimeType         string
	OriginalFilename string // of a document: what it was called for downloads
	FocalPointX      *int
	FocalPointY      *int

	ReplacedBy uint
	ReplacedAt time.Time `gorm:"not null"` // in UTC, because SQLite compares it as a text
}

func (FormerFile) TableName() string { return "gotail_former_files" }

func (f *FormerFile) parts() parts {
	p := nowhere()
	p.file, p.w, p.h, p.size, p.mime, p.name, p.x, p.y = &f.File, &f.Width, &f.Height, &f.FileSize, &f.MimeType, &f.OriginalFilename, &f.FocalPointX, &f.FocalPointY
	return p
}

// thumbnail is where the thumbnail of a picture is, unless it had none.
func (f *FormerFile) thumbnail() string { return f.Kept + ".webp" }

func (f *FormerFile) store(db *gorm.DB) error {
	return db.Model(f).UpdateColumns(map[string]any{"is_kept": f.IsKept, "is_online": f.IsOnline}).Error
}

func isFormer(db *gorm.DB, file string) (bool, error) {
	var n int64
	err := db.Model(&FormerFile{}).Where("file = ?", file).Count(&n).Error
	return n > 0, err
}

// lockedFormer is locked for a former file. It does nothing when that is gone.
func (s *Store) lockedFormer(ctx context.Context, id uint, fn func(db *gorm.DB, f *FormerFile) error) error {
	err := lockedRow(s.db.WithContext(ctx), id, fn)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

// putAway takes what an image or a document had before offline, once the database says so. The program can end at any moment, so there are two
// copies of a file first, then the database says that the second one is complete, and then the first one goes.
func (s *Store) putAway(ctx context.Context, kind string, id uint) error {
	return s.eachFormer(ctx, s.db.Where("kind = ? AND object_id = ? AND is_online", kind, id), s.settleFormer)
}

// eachFormer runs fn for some former files, while nobody else in this program moves a file of the same image or document.
func (s *Store) eachFormer(ctx context.Context, which *gorm.DB, fn func(ctx context.Context, id uint) error) error {
	var all []FormerFile
	if err := which.WithContext(ctx).Select("id", "kind", "object_id").Order("id").Find(&all).Error; err != nil {
		return err
	}
	var failed []error
	for _, f := range all {
		release, err := s.turn(ctx, &trash.Entry{Kind: f.Kind, ObjectID: f.ObjectID})
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		err = fn(ctx, f.ID)
		if release(); err != nil {
			failed = append(failed, err)
		}
		if len(failed) == 10 { // the storage does not answer
			break
		}
	}
	return errors.Join(failed...)
}

func (s *Store) settleFormer(ctx context.Context, id uint) error {
	if err := s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
		if !f.IsOnline || f.IsKept {
			return nil
		}
		if err := s.deleteKept(ctx, f); err != nil { // the rest of a try before, or of the file that takes the place of this one
			return err
		}
		if f.File == "" || f.Kept == "" || !s.hasTrash {
			return nil
		}
		isThere, err := s.storage.Exists(ctx, f.File)
		if err == nil && isThere {
			err = s.keepFormer(ctx, db, f)
		}
		if f.IsKept = isThere; err != nil {
			return err
		}
		return f.store(db)
	}); err != nil {
		return err
	}
	return s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
		if err := s.takeOffline(ctx, db, f); err != nil { // Windows refuses it while a visitor is reading the file
			return err
		}
		f.IsOnline = false
		return f.store(db)
	})
}

func (s *Store) keepFormer(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	if err := s.copyFile(ctx, f.File, f.Kept); err != nil || f.Kind != trash.Image {
		return err
	}
	var thumbnail []string
	err := db.Model(&StoredRendition{}).Where("image_id = ? AND filter_spec = ? AND source = ?", f.ObjectID, thumbSpec, f.File).Pluck("file", &thumbnail).Error
	if err != nil || len(thumbnail) == 0 {
		return err
	}
	if isThere, err := s.storage.Exists(ctx, thumbnail[0]); err != nil || !isThere {
		return err
	}
	return s.copyFile(ctx, thumbnail[0], f.thumbnail())
}

func (s *Store) deleteKept(ctx context.Context, f *FormerFile) error {
	if f.Kept == "" {
		return nil
	}
	return errors.Join(s.storage.Delete(ctx, f.Kept), s.storage.Delete(ctx, f.thumbnail()))
}

// takeOffline deletes the copies of a former file, and then the file itself where visitors find it, unless a row of the project names it.
func (s *Store) takeOffline(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	if f.File == "" {
		return nil
	}
	if f.Kind == trash.Image {
		if err := s.emptyCopies(ctx, db, f.ObjectID, f.File); err != nil {
			return err
		}
	}
	if isShared, err := isNamed(db, shelfOf(f.Kind).dir, f.File); err != nil || isShared {
		return err
	}
	return s.storage.Delete(ctx, f.File)
}

// FinishReplacing puts away the files that were replaced in a transaction of the project, whose end nobody knows, or just before the program
// has ended. GoTail calls it, applications never do.
func (s *Store) FinishReplacing(ctx context.Context) error {
	return s.eachFormer(ctx, s.db.Where("is_online"), s.settleFormer)
}

// finishFormer looks at all former files once a day. What is kept is online again if the program has ended while somebody wanted to use it
// again, and an image or a document may be gone.
func (s *Store) finishFormer(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	return errors.Join(
		s.FinishReplacing(ctx),
		s.eachFormer(ctx, db.Where("is_kept"), func(ctx context.Context, id uint) error {
			var f FormerFile
			if err := db.Limit(1).Find(&f, id).Error; err != nil || f.File == "" {
				return err
			}
			if isThere, err := s.storage.Exists(ctx, f.File); err != nil || !isThere {
				return err
			}
			return s.settleFormer(ctx, id)
		}),
		s.eachFormer(ctx, db.Where("NOT EXISTS (?) AND NOT EXISTS (?) AND NOT EXISTS (?)",
			db.Table("? AS i", clause.Table{Name: ImageTable()}).Select("1").Where("gotail_former_files.kind = ? AND i.id = gotail_former_files.object_id", trash.Image),
			db.Table("? AS d", clause.Table{Name: DocumentTable()}).Select("1").Where("gotail_former_files.kind = ? AND d.id = gotail_former_files.object_id", trash.Document),
			db.Table("gotail_trash AS t").Select("1").Where("t.kind = gotail_former_files.kind AND t.object_id = gotail_former_files.object_id"),
		), s.forgetFormer),
	)
}

// forgetFormer deletes a former file with its address, because its image or document is gone for good.
func (s *Store) forgetFormer(ctx context.Context, id uint) error {
	return s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
		if err := errors.Join(s.deleteKept(ctx, f), s.takeOffline(ctx, db, f)); err != nil {
			return err
		}
		return db.Delete(f).Error
	})
}

// DropFormer deletes the files that were replaced before a time. Their addresses stay. It returns how many there were. GoTail calls it,
// applications never do.
func (s *Store) DropFormer(ctx context.Context, before time.Time) (n int64, err error) {
	err = s.eachFormer(ctx, s.db.Where("is_kept AND NOT is_online AND replaced_at < ?", before.UTC()), func(ctx context.Context, id uint) error {
		return s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
			if !f.IsKept || f.IsOnline {
				return nil
			}
			if err := s.deleteKept(ctx, f); err != nil {
				return err
			}
			n++
			f.IsKept = false
			return f.store(db)
		})
	})
	return n, err
}

// FormerFiles are the files that an image or a document had and that are kept, the last one first. kind is "image" or "document". GoTail
// calls it, applications never do.
func (s *Store) FormerFiles(ctx context.Context, kind string, id uint) (all []FormerFile, err error) {
	db := s.db.WithContext(ctx).Where("kind = ? AND object_id = ?", kind, id).Order("replaced_at DESC, id DESC").Session(&gorm.Session{})
	if err := db.Find(&all).Error; err != nil {
		return nil, err
	}
	if slices.ContainsFunc(all, func(f FormerFile) bool { return f.IsOnline }) { // code has replaced it just now, see FinishReplacing
		if err := s.putAway(ctx, kind, id); err != nil {
			s.logf("putting away the former files of %s %d: %v", kind, id, err)
		}
		if err := db.Find(&all).Error; err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(all, func(f FormerFile) bool { return !f.IsKept }), nil
}

// OpenFormer opens a file that is kept, or its thumbnail, which may be the file itself. GoTail calls it, applications never do.
func (s *Store) OpenFormer(ctx context.Context, f *FormerFile, isThumbnail bool) (file io.ReadCloser, mimeType string, err error) {
	if !f.IsKept {
		return nil, "", gorm.ErrRecordNotFound
	}
	if isThumbnail {
		if file, err = s.storage.Get(ctx, f.thumbnail()); err == nil {
			return file, "image/webp", nil
		}
	}
	file, err = s.storage.Get(ctx, f.Kept)
	return file, f.MimeType, err
}

// UseAgain gives an image or a document a former file back, at its old address. What it has now becomes a former one. GoTail calls it,
// applications never do.
func (s *Store) UseAgain(ctx context.Context, former uint) error {
	var f FormerFile
	if err := lookup.First(s.db.WithContext(ctx), &f, former); err != nil {
		return err
	}
	sh := shelfOf(f.Kind)
	c := &change{seen: sh.blank(), record: sh.blank()}
	db := s.db.WithContext(ctx)
	if err := errors.Join(lookup.First(db, c.seen, f.ObjectID), lookup.First(db, c.record, f.ObjectID)); err != nil {
		return err
	}
	p, old := c.record.parts(), c.seen.parts()
	p.take(f.parts())
	if sh == documents && !isNamedByFile(old) {
		*p.name = *old.name
	}
	if err := s.ask(ctx, db, c.record); err != nil {
		return err
	}
	release, err := s.turn(ctx, &trash.Entry{Kind: f.Kind, ObjectID: f.ObjectID})
	if err != nil {
		return err
	}
	defer release()
	left := former // to be put away: this one again, or the one that is former now
	err = lockedRow(db, former, func(db *gorm.DB, f *FormerFile) error {
		if err := s.bringBack(ctx, db, f); err != nil {
			return err
		}
		next, err := s.on(db).exchange(ctx, c, f)
		if err == nil {
			left = next
		}
		return err
	})
	if err := s.settleFormer(context.WithoutCancel(ctx), left); err != nil { // also when the request is over
		s.logf("putting away the former file of %s %d: %v", f.Kind, f.ObjectID, err)
	}
	if err == nil {
		hooks.Fire(ctx, hooks.HookAfterSave, c.record)
	}
	return err
}

// bringBack puts a second copy of a former file where it was.
func (s *Store) bringBack(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	isThere, err := f.IsKept, error(nil)
	if isThere {
		isThere, err = s.storage.Exists(ctx, f.Kept)
	}
	if err != nil {
		return err
	} else if !isThere {
		return refusal.New("This file is not kept any more.")
	}
	if isShared, err := isNamed(db, shelfOf(f.Kind).dir, f.File); err != nil || isShared {
		return err // it is still there
	}
	if err := s.storage.Delete(ctx, f.File); err != nil { // what a crash has left
		return err
	}
	return s.copyFile(ctx, f.Kept, f.File)
}

// NowAt is where the file is by now that was at a path: the copy that takes the place of a former one, or the file that an image or a
// document has today. The site asks it for a path without a file. GoTail calls it, applications never do.
func (s *Store) NowAt(ctx context.Context, path string) (string, error) {
	db := s.db.WithContext(ctx)
	var copied StoredRendition
	err := lookup.First(db.Where("file = ?", path), &copied)
	if err == nil { // it makes only what was made before, and not whatever size somebody writes into an address
		filter, _, _ := strings.Cut(copied.FilterSpec, "@") // the rest is the focal point
		made, err := s.MakeRendition(ctx, copied.ImageID, filter)
		if err != nil {
			return "", err
		}
		return made.File, nil
	}
	var f FormerFile
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = lookup.First(db.Where("file = ?", path).Order("id DESC"), &f)
	}
	if err != nil {
		return "", err
	}
	record := shelfOf(f.Kind).blank()
	if err := lookup.First(db, record, f.ObjectID); err != nil {
		return "", err
	}
	if file := *record.parts().file; file != path && file != "" {
		return file, nil
	}
	return "", gorm.ErrRecordNotFound
}
