// Package trash keeps what was deleted, until somebody restores it or its time is over.
package trash

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/auth"
	"gotail.org/core/versioning"
	"gotail.org/internal/lookup"
	"gotail.org/internal/rowlock"
)

// The kinds of things. A snippet has the kind that its history has, such as "snippet:authors".
const (
	Page     = "page"
	Image    = "image"
	Document = "document"

	// Nobody sees this.
	File = "file" // only the copy of a file, whose image or document is not deleted yet, or was restored
)

// Dir is where the files are in the storage. GoTail serves none of them.
const Dir = "trash/"

// Entry is one deleted thing, with its rows as the database had them.
type Entry struct {
	ID       uint   `gorm:"primaryKey"`
	Kind     string `gorm:"not null;index:idx_gotail_trash_object,priority:1"`
	ObjectID uint   `gorm:"not null;index:idx_gotail_trash_object,priority:2"`
	Title    string `gorm:"not null"`
	Type     string // the content type of a page
	Below    int    `gorm:"not null;default:0"` // how many pages below a page went with it
	ParentID uint   // the page that a page was below
	File     string // where the file of an image or a document is now
	// Live is set when visitors saw the page, or one below it.
	Live bool    `gorm:"not null;default:false"`
	Data []Table `gorm:"type:text;serializer:json;not null"`
	// Belongings are rows of the project's tables that the database deletes along with those in Data.
	Belongings []Table `gorm:"type:text;serializer:json"`
	DeletedBy  uint
	DeletedAt  time.Time `gorm:"not null;index"` // in UTC, because SQLite compares it as a text
}

func (Entry) TableName() string { return "gotail_trash" }

var on atomic.Bool

// UseDefault says for the whole process whether new stores have a trash. Without one they
// delete right away.
func UseDefault(isOn bool) { on.Store(isOn) }

func On() bool { return on.Load() }

// Put keeps e for the account in ctx, before its row is deleted. Without a trash it forgets the
// history of e instead.
func Put(ctx context.Context, tx *gorm.DB, e *Entry, hasTrash bool) error {
	if !hasTrash {
		return forgetHistory(ctx, tx, e)
	}
	var err error
	if e.Belongings, err = cascade(tx, e.Data[0], map[string]bool{}); err != nil {
		return err
	}
	if session := auth.SessionFrom(ctx); session != nil {
		e.DeletedBy = session.UserID
	}
	e.DeletedAt = time.Now().UTC()
	return tx.Save(e).Error // it may have been a File
}

// Discard deletes the row of model with the ID of e, which the trash keeps if there is one. Of two
// deletions at once the second finds nothing.
func Discard(ctx context.Context, db *gorm.DB, model any, e *Entry, hasTrash bool) error {
	return rowlock.ByID(db.WithContext(ctx), model, e.ObjectID, func(tx *gorm.DB) error {
		own := clause.Eq{Column: clause.PrimaryColumn, Value: e.ObjectID}
		row, err := Read(tx.Model(model).Where(own))
		if err != nil {
			return err
		}
		if len(row.Rows) == 0 {
			return gorm.ErrRecordNotFound
		}
		e.Data = []Table{row}
		if err := Put(ctx, tx, e, hasTrash); err != nil {
			return err
		}
		gone := tx.Where(own)
		if hasTrash {
			gone = gone.Unscoped() // a model may have a DeletedAt of its own
		}
		return gone.Delete(model).Error
	})
}

// Take gives e to one caller only, who has to put its rows back in the same transaction.
func Take(tx *gorm.DB, id uint) (*Entry, error) {
	var taken []Entry
	if err := tx.Clauses(clause.Returning{}).Where("id = ?", id).Delete(&taken).Error; err != nil {
		return nil, err
	}
	if len(taken) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &taken[0], nil
}

// Find returns an entry with its rows.
func Find(db *gorm.DB, id uint) (*Entry, error) {
	var e Entry
	return &e, lookup.First(db, &e, id)
}

// Empty deletes the entries that which selects for good, with their files and their history. It
// returns how many there were.
func Empty(ctx context.Context, db *gorm.DB, deleteFile func(ctx context.Context, id uint) error, which func(q *gorm.DB) *gorm.DB) (n int64, err error) {
	db = db.WithContext(ctx)
	var ids []uint
	if err := which(db.Model(&Entry{}).Where("kind <> ?", File)).Order("id").Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	var failed []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return n, errors.Join(append(failed, ctx.Err())...)
		}
		e, err := Find(db, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue // restored, or another server was faster
		}
		// The file goes first: if that fails, the entry is still there for the next time.
		if err == nil && e.File != "" {
			err = deleteFile(ctx, id)
		}
		if err == nil {
			err = db.Transaction(func(tx *gorm.DB) error {
				if _, err := Take(tx, id); err != nil {
					return err
				}
				n++
				return forgetHistory(ctx, tx, e)
			})
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			failed = append(failed, err)
		}
	}
	return n, errors.Join(failed...)
}

func forgetHistory(ctx context.Context, tx *gorm.DB, e *Entry) error {
	of := map[string][]uint{}
	switch e.Kind {
	case Image, Document: // they have none
	case Page:
		for i := range e.Data[0].Rows {
			contentType := e.Data[0].Text(i, "content_type")
			of[contentType] = append(of[contentType], e.Data[0].ID(i, "id"))
		}
	default:
		of[e.Kind] = []uint{e.ObjectID}
	}
	for contentType, ids := range of {
		if err := versioning.NewStore(tx).Forget(ctx, contentType, ids...); err != nil {
			return err
		}
	}
	return nil
}
