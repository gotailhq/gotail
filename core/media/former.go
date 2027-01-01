package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
)

// FormerFile is a file that an image or a document had until somebody has replaced it, or has put the image into the trash bin. Its address
// stays taken, and leads to the file of today. The file itself is kept for a while, where no visitor finds it, and can be used again.
type FormerFile struct {
	ID       uint   `gorm:"primarykey"`
	File     string `gorm:"not null;index"`                                           // its address
	Kind     string `gorm:"not null;index:idx_gotail_former_files_object,priority:1"` // trash.Image or trash.Document
	ObjectID uint   `gorm:"not null;index:idx_gotail_former_files_object,priority:2"`

	Kept     string `gorm:"not null;default:''"`    // where it is now, below trash.Dir
	IsKept   bool   `gorm:"not null;default:false"` // it is there, and complete
	IsOnline bool   `gorm:"not null;default:false"` // it may still be at its address, and has to be put away
	// IsDeleted is set while its image or document is in the trash bin, and IsBack when that is not there any more and the file has to
	// follow. After that there is no such row.
	IsDeleted bool `gorm:"not null;default:false"`
	IsBack    bool `gorm:"not null;default:false"`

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
	return db.Model(f).UpdateColumns(map[string]any{"file": f.File, "is_kept": f.IsKept, "is_online": f.IsOnline}).Error
}

func isFormer(db *gorm.DB, file string) (bool, error) {
	var n int64
	err := db.Model(&FormerFile{}).Where("file = ?", file).Count(&n).Error
	return n > 0, err
}

// lockedFormer is lockedRow, and does nothing when there is no such row any more.
func (s *Store) lockedFormer(ctx context.Context, id uint, fn func(db *gorm.DB, f *FormerFile) error) error {
	err := s.lockedRow(ctx, id, fn)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

// settle lets the files of some images or documents go where the database says.
func (s *Store) settle(ctx context.Context, kind string, ids ...uint) error {
	return s.eachFormer(ctx, about(s.db, shelfOf(kind), ids).Where("is_online OR is_back"), s.settleFormer)
}

// eachFormer runs fn for some former files, while nobody else in this program moves a file of the same image or document.
func (s *Store) eachFormer(ctx context.Context, which *gorm.DB, fn func(ctx context.Context, id uint) error) error {
	var all []FormerFile
	if err := which.WithContext(ctx).Select("id", "kind", "object_id").Order("id").Find(&all).Error; err != nil {
		return err
	}
	var failed []error
	inARow := 0
	for _, f := range all {
		release, err := s.turn(ctx, f.Kind, f.ObjectID)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		err = fn(ctx, f.ID)
		if release(); err == nil {
			inARow = 0
			continue
		}
		failed = append(failed, fmt.Errorf("%s %d: %w", f.Kind, f.ObjectID, err))
		if inARow++; inARow == 10 { // the storage does not answer
			break
		}
	}
	return errors.Join(failed...)
}

func (s *Store) settleFormer(ctx context.Context, id uint) error {
	for range 4 { // more than there are steps
		isDone := true
		err := s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) (err error) {
			if f.IsBack {
				isDone, err = s.bringHome(ctx, db, f)
			} else {
				isDone, err = s.putAway(ctx, db, f)
			}
			return err
		})
		if err != nil || isDone {
			return err
		}
	}
	return nil
}

// comeHome is settle for somebody who needs the file of something that has come back from the trash bin just now.
func (s *Store) comeHome(ctx context.Context, kind string, id uint) error {
	if s.storage == nil {
		return nil
	}
	return s.eachFormer(ctx, about(s.db, shelfOf(kind), []uint{id}).Where("is_back"), s.settleFormer)
}

// The program can end at any moment, and so can a transaction. So there are two copies of a file first, then the database says so, and then one
// of them goes. That is a step each, and none of them believes the database that a second copy is there.

// putAway takes a former file offline.
func (s *Store) putAway(ctx context.Context, db *gorm.DB, f *FormerFile) (isDone bool, err error) {
	if f.IsOnline && f.Kept != "" && f.File != "" {
		isThere, err := s.storage.Exists(ctx, f.File)
		if err == nil && f.IsKept {
			f.IsKept, err = s.storage.Exists(ctx, f.Kept)
		}
		if err == nil && !f.IsKept { // there may be the rest of a try before, or of the file that takes the place of this one
			err = s.deleteKept(ctx, f)
		}
		if err == nil && !f.IsKept && isThere {
			if err = s.keepFormer(ctx, db, f); err == nil {
				f.IsKept = true
				return false, f.store(db)
			}
		}
		if err != nil {
			return true, err
		}
	}
	isOnline, err := s.isOnline(ctx, f)
	if err != nil || !isOnline {
		return true, err
	}
	if err := s.takeOffline(ctx, db, f); err != nil { // Windows refuses it while a visitor is reading the file
		return true, err
	}
	f.IsOnline = false
	return true, f.store(db)
}

// isOnline reports whether a former file is at its address. The program may have ended while somebody wanted to use it again, and code of the
// project can have put another file there.
func (s *Store) isOnline(ctx context.Context, f *FormerFile) (bool, error) {
	if f.IsOnline || !f.IsKept {
		return f.IsOnline, nil
	}
	for _, file := range []string{f.File, f.Kept} {
		if isThere, err := s.storage.Exists(ctx, file); err != nil || !isThere {
			return false, err
		}
	}
	return s.isStartOf(ctx, f.File, f.Kept)
}

// bringHome puts the file of something that has come back from the trash bin where it was, or beside that when the project has put a file of
// its own there. Then it is not a former one any more.
func (s *Store) bringHome(ctx context.Context, db *gorm.DB, f *FormerFile) (isDone bool, err error) {
	isThere, err := s.storage.Exists(ctx, f.File)
	if err != nil {
		return true, err
	}
	if f.IsOnline && isThere || !f.IsKept { // or it was lost already when the rest was deleted
		return true, s.endFormer(ctx, db, f)
	}
	if isKept, err := s.storage.Exists(ctx, f.Kept); err != nil {
		return true, err
	} else if !isKept && isThere { // see isWhereItWas
		return true, s.endFormer(ctx, db, f)
	} else if !isKept {
		s.logf("%s %d has come back from the trash bin without its file: %s is gone", f.Kind, f.ObjectID, f.Kept)
		return true, db.Model(f).UpdateColumns(map[string]any{"is_back": false, "is_kept": false}).Error
	}
	if isThere {
		if isOurs, err := s.isStartOf(ctx, f.File, f.Kept); err != nil {
			return true, err
		} else if !isOurs {
			return false, s.findPlace(ctx, db, f)
		}
		if err := s.storage.Delete(ctx, f.File); err != nil { // what a crash has left
			return true, err
		}
	}
	if err := s.copyFile(ctx, f.Kept, f.File); err != nil {
		return true, err
	}
	f.IsOnline = true
	return false, f.store(db)
}

// isWhereItWas is for a file that should be kept and is not. Somebody may have put a folder from a backup in place of the one of today, and
// nobody had deleted or replaced it there. GoTail gives its address to no other file.
func (s *Store) isWhereItWas(ctx context.Context, f *FormerFile) (bool, error) {
	return s.storage.Exists(ctx, f.File)
}

// findPlace gives a file that comes back another address, before it is there.
func (s *Store) findPlace(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	free, leave, err := s.freeName(ctx, db, path.Dir(f.File), path.Base(f.File))
	if err != nil {
		return err
	}
	defer leave()
	was := f.File
	f.File = free
	return errors.Join(f.store(db), db.Model(shelfOf(f.Kind).blank()).Where("id = ? AND file = ?", f.ObjectID, was).UpdateColumn("file", free).Error)
}

// endFormer forgets the second copy, unless somebody has deleted the rest again meanwhile.
func (s *Store) endFormer(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	f.IsKept, f.IsOnline = false, true
	if err := f.store(db); err != nil {
		return err
	}
	if err := s.deleteKept(ctx, f); err != nil {
		return err
	}
	return db.Where("is_back").Delete(f).Error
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
	if err = s.copyFile(ctx, thumbnail[0], f.thumbnail()); err != nil {
		if isThere, failed := s.storage.Exists(ctx, thumbnail[0]); failed == nil && !isThere {
			return nil // whoever has just replaced the file deletes it as well, and OpenFormer does without
		}
	}
	return err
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

// Settle lets the files follow that were replaced, deleted or restored in a transaction of the project, whose end nobody knows, by a program
// that does not have them, or just before the program has ended. GoTail calls it, applications never do.
func (s *Store) Settle(ctx context.Context) error {
	return s.eachFormer(ctx, s.db.Where("is_online OR is_back"), s.settleFormer)
}

// finishFormer looks at all former files.
func (s *Store) finishFormer(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	isGone := db.Where("NOT EXISTS (?) AND NOT EXISTS (?)",
		db.Table("? AS i", clause.Table{Name: ImageTable()}).Select("1").Where("gotail_former_files.kind = ? AND i.id = gotail_former_files.object_id", trash.Image),
		db.Table("? AS d", clause.Table{Name: DocumentTable()}).Select("1").Where("gotail_former_files.kind = ? AND d.id = gotail_former_files.object_id", trash.Document),
	)
	return errors.Join(s.eachFormer(ctx, db.Where("is_online OR is_back OR is_kept"), s.settleFormer), s.eachFormer(ctx, isGone, s.forgetFormer))
}

// forgetFormer deletes a former file with its address, because its image or document is gone for good.
func (s *Store) forgetFormer(ctx context.Context, id uint) error {
	return s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
		isOnline, err := s.isOnline(ctx, f)
		if err == nil && isOnline {
			err = s.takeOffline(ctx, db, f)
		}
		if err == nil {
			err = s.deleteKept(ctx, f)
		}
		if err != nil {
			return err
		}
		return db.Delete(f).Error
	})
}

// DropFormer deletes the files that were replaced before a time. Their addresses stay. It returns how many there were. GoTail calls it,
// applications never do.
func (s *Store) DropFormer(ctx context.Context, before time.Time) (n int64, err error) {
	err = s.eachFormer(ctx, s.db.Where("is_kept AND NOT (is_online OR is_deleted OR is_back) AND replaced_at < ?", before.UTC()), func(ctx context.Context, id uint) error {
		return s.lockedFormer(ctx, id, func(db *gorm.DB, f *FormerFile) error {
			if !f.IsKept || f.IsOnline || f.IsDeleted || f.IsBack {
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
	db := s.db.WithContext(ctx).Where("kind = ? AND object_id = ? AND NOT (is_deleted OR is_back)", kind, id).Order("replaced_at DESC, id DESC").Session(&gorm.Session{})
	if err := db.Find(&all).Error; err != nil {
		return nil, err
	}
	if slices.ContainsFunc(all, func(f FormerFile) bool { return f.IsOnline }) { // code has replaced it just now, see Settle
		if err := s.settle(ctx, kind, id); err != nil {
			s.logf("a former file is still online: %v", err)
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
	db := s.db.WithContext(ctx)
	if err := lookup.First(db.Where("NOT (is_deleted OR is_back)"), &f, former); err != nil {
		return err
	}
	if err := s.comeHome(ctx, f.Kind, f.ObjectID); err != nil {
		return err
	}
	sh := shelfOf(f.Kind)
	c := &change{seen: sh.blank(), record: sh.blank()}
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
	err := s.swap(ctx, &f, c)
	for errors.Is(err, errOnItsWay) { // another program has brought it back from the trash bin just now
		if err = s.comeHome(ctx, f.Kind, f.ObjectID); err == nil {
			err = s.swap(ctx, &f, c)
		}
	}
	if err != nil {
		return err
	}
	hooks.Fire(sectionctx.With(ctx, nil), hooks.HookAfterSave, c.record)
	return nil
}

var errOnItsWay = errors.New("media: the file of today is not back from the trash bin yet")

func (s *Store) swap(ctx context.Context, f *FormerFile, c *change) error {
	release, err := s.turn(ctx, f.Kind, f.ObjectID)
	if err != nil {
		return err
	}
	defer release()
	var next uint
	err = s.lockedRow(ctx, f.ID, func(db *gorm.DB, f *FormerFile) (err error) {
		if err = s.bringBack(ctx, db, f); err == nil {
			next, err = s.on(db).exchange(ctx, c, f)
		}
		return err
	})
	if err != nil {
		next = f.ID // this one again, and not the one that would be former now
	}
	if err := s.settleFormer(context.WithoutCancel(ctx), next); err != nil { // also when the request is over
		s.logf("a former file is still online: %s %d: %v", f.Kind, f.ObjectID, err)
	}
	return err
}

// bringBack puts a second copy of a former file where it was.
func (s *Store) bringBack(ctx context.Context, db *gorm.DB, f *FormerFile) error {
	gone := refusal.New("This file is not kept any more.")
	if !f.IsKept {
		return gone
	}
	if isKept, err := s.storage.Exists(ctx, f.Kept); err != nil {
		return err
	} else if !isKept {
		if isThere, err := s.isWhereItWas(ctx, f); err != nil || isThere {
			return err
		}
		return gone
	}
	isShared, err := isNamed(db, shelfOf(f.Kind).dir, f.File)
	if err == nil && isShared { // then it is still there, unless code has stored the address alone
		isShared, err = s.storage.Exists(ctx, f.File)
	}
	if err != nil || isShared {
		return err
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
		err = lookup.First(db.Where("file = ?", path).Order("is_back DESC, id DESC"), &f)
	}
	if err == nil && f.IsBack {
		err = s.comeHome(ctx, f.Kind, f.ObjectID)
	}
	if err != nil {
		return "", err
	}
	record := shelfOf(f.Kind).blank()
	if err := lookup.First(db, record, f.ObjectID); err != nil {
		return "", err
	}
	if file := *record.parts().file; file != "" && (file != path || f.IsBack) {
		return file, nil
	}
	return "", gorm.ErrRecordNotFound
}
