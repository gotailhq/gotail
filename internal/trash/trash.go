// Package trash keeps what was deleted, until somebody restores it or its time is over.
package trash

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/auth"
	"gotail.org/core/versioning"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/lookup"
	"gotail.org/internal/rowlock"
)

// The kinds of things. A snippet has the kind that its history has, such as "snippet:authors".
const (
	Page     = "page"
	Image    = "image"
	Document = "document"

	// Nobody sees these.
	Rest = "rest" // more rows of a page and those below it: ObjectID is the ID of its entry, see Add
	File = "file" // only the copy of a file, whose image or document is not deleted yet, or was restored
)

// Dir is where the files are in the storage. GoTail serves none of them.
const Dir = "trash/"

// Portion is how many pages of a section are in memory at once with everything that they have. A section may have thousands.
const Portion = 200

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
	// Referrers are rows of the project that have referred to those in Data and Belongings.
	Referrers []Referrers `gorm:"type:text;serializer:json"`
	DeletedBy uint
	DeletedAt time.Time `gorm:"not null;index"` // in UTC, because SQLite compares it as a text

	seen map[identity]bool // the rows that are in it so far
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
	top := e.Data[0]
	for some := range slices.Chunk(top.Rows, Portion) {
		var rest Entry
		err := rest.cascade(tx, Table{top.Name, top.Columns, some}, e.taken())
		switch {
		case err != nil:
		case len(top.Rows) <= Portion:
			e.Belongings, e.Referrers = append(e.Belongings, rest.Belongings...), append(e.Referrers, rest.Referrers...)
		case len(rest.Belongings)+len(rest.Referrers) > 0:
			err = e.addRest(ctx, tx, &rest)
		}
		if err != nil {
			return err
		}
	}
	return e.save(ctx, tx)
}

// IsAlone reports whether the project has nothing that belongs to these rows, and nothing that refers to them.
func IsAlone(tx *gorm.DB, rows Table) (bool, error) {
	var e Entry
	err := e.cascade(tx, rows, e.taken())
	return len(e.Belongings)+len(e.Referrers) == 0, err
}

// PutAll is Put for many entries whose rows are all alone.
func PutAll(ctx context.Context, tx *gorm.DB, entries []*Entry) error {
	for _, e := range entries {
		e.stamp(ctx)
	}
	return tx.CreateInBatches(entries, 100).Error
}

func (e *Entry) save(ctx context.Context, tx *gorm.DB) error {
	e.stamp(ctx)
	return tx.Save(e).Error // it may be there already
}

func (e *Entry) stamp(ctx context.Context) {
	if session := auth.SessionFrom(ctx); session != nil {
		e.DeletedBy = session.UserID
	}
	if e.DeletedAt.IsZero() {
		e.DeletedAt = time.Now().UTC()
	}
}

func (e *Entry) taken() map[identity]bool {
	if e.seen == nil {
		e.seen = map[identity]bool{}
	}
	return e.seen
}

// Add takes some rows of a table into e, before Put and before they are deleted, with what belongs to them. A section can have thousands
// of pages, so their rows come in portions, and all but the first of a table go into entries of their own at once: never is everything
// in memory.
func (e *Entry) Add(ctx context.Context, tx *gorm.DB, rows Table) error {
	rest := Entry{Data: []Table{rows}}
	if err := rest.cascade(tx, rows, e.taken()); err != nil {
		return err
	}
	if !slices.ContainsFunc(e.Data, func(t Table) bool { return t.Name == rows.Name }) {
		e.Data, e.Belongings, e.Referrers = append(e.Data, rows), append(e.Belongings, rest.Belongings...), append(e.Referrers, rest.Referrers...)
		return nil
	}
	return e.addRest(ctx, tx, &rest)
}

func (e *Entry) addRest(ctx context.Context, tx *gorm.DB, rest *Entry) error {
	if e.ID == 0 {
		// A version that does not know Rest cannot write this table. So it restores nothing, instead of a part of the section.
		e.Data = append(e.Data, Table{Name: e.TableName()})
		if err := e.save(ctx, tx); err != nil {
			return err
		}
	}
	rest.Kind, rest.ObjectID, rest.DeletedAt = Rest, e.ID, e.DeletedAt
	return tx.Create(rest).Error
}

// TakeRest hands over the rows that are in entries of their own, one after the other, for the caller of Take. It writes what belongs
// to them, and leaves what the database refuses to PutBack.
func (e *Entry) TakeRest(tx *gorm.DB, write func(rows []Table) error) error {
	var ids []uint
	if err := tx.Model(&Entry{}).Where("kind = ? AND object_id = ?", Rest, e.ID).Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		rest, err := Take(tx, id)
		if err == nil {
			err = write(rest.Data)
		}
		if err != nil {
			return err
		}
		for _, t := range rest.Belongings {
			if t.Try(tx, nil) != nil {
				e.Belongings = append(e.Belongings, t)
			}
		}
		e.Referrers = append(e.Referrers, rest.Referrers...)
	}
	return nil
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
		return cleancommit.ErrorOf(gone.Delete(model))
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
	e := &taken[0]
	e.Data = slices.DeleteFunc(e.Data, func(t Table) bool { return t.Name == e.TableName() }) // see addRest
	return e, nil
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
	if err := which(db.Model(&Entry{}).Where("kind NOT IN ?", []string{Rest, File})).Order("id").Pluck("id", &ids).Error; err != nil {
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
	gone := db.Where("kind = ? AND object_id NOT IN (?)", Rest, db.Model(&Entry{}).Select("id")).Delete(&Entry{})
	return n, errors.Join(append(failed, gone.Error)...)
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
