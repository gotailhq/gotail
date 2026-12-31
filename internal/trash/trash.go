// Package trash lists what is in the trash bin. That stays in its own table meanwhile, with the time in deleted_at.
package trash

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
)

// The kinds of things. A snippet has the kind that its history has, such as "snippet:authors".
const (
	Page     = "page"
	Image    = "image"
	Document = "document"
)

// Dir is where the files are in the storage. GoTail serves none of them.
const Dir = "trash/"

// Entry is one deleted thing.
type Entry struct {
	ID       uint   `gorm:"primaryKey"`
	Kind     string `gorm:"not null;index:idx_gotail_trash_object,priority:1"`
	ObjectID uint   `gorm:"not null;index:idx_gotail_trash_object,priority:2"`
	Title    string `gorm:"not null"`
	Type     string // the content type of a page
	Below    int    `gorm:"not null;default:0"` // how many pages below a page went with it
	ParentID uint   // the page that a page was below
	// Live is set when visitors saw the page, or one below it.
	Live      bool `gorm:"not null;default:false"`
	DeletedBy uint
	DeletedAt time.Time `gorm:"not null;index"` // in UTC, because SQLite compares it as a text
}

func (Entry) TableName() string { return "gotail_trash" }

var on atomic.Bool

// UseDefault says for the whole process whether there is a trash bin. Without one, everything is
// deleted right away.
func UseDefault(isOn bool) { on.Store(isOn) }

func On() bool { return on.Load() }

// FieldOf is the field of a snippet type that lets its entries go to the trash bin: a gorm.DeletedAt, whatever its name. It is nil without one.
func FieldOf(db *gorm.DB, model any) *schema.Field {
	stmt := &gorm.Statement{DB: db}
	if stmt.Parse(model) != nil {
		return nil
	}
	for _, f := range stmt.Schema.Fields {
		if f.DBName != "" && f.FieldType == reflect.TypeFor[gorm.DeletedAt]() {
			return f
		}
	}
	return nil
}

// Migrate brings the table up to date. Before v0.1.4 it had the only copy of what was deleted, and that does not fit any more. Its history
// goes with it, and so do its files, as if they were former ones of a picture that is gone. The other tables have to be there.
func Migrate(db *gorm.DB) error {
	if db.Migrator().HasColumn(&Entry{}, "data") {
		err := errors.Join(
			db.Exec("INSERT INTO gotail_former_files (file, kind, object_id, kept, replaced_at) SELECT '', ?, 0, file, deleted_at FROM gotail_trash WHERE file <> ''", Image).Error,
			db.Exec("DELETE FROM gotail_revisions WHERE EXISTS (SELECT 1 FROM gotail_trash t WHERE t.kind = content_type AND t.object_id = gotail_revisions.object_id) "+
				"OR content_type NOT LIKE 'snippet:%' AND NOT EXISTS (SELECT 1 FROM gotail_pages p WHERE p.id = object_id)").Error,
			db.Migrator().DropTable(&Entry{}),
		)
		if err != nil {
			return err
		}
	}
	return migrate.Tables(db, &Entry{})
}

// Put lists things that were deleted just now, by the account in ctx.
func Put(ctx context.Context, tx *gorm.DB, entries ...*Entry) error {
	for _, e := range entries {
		if session := auth.SessionFrom(ctx); session != nil {
			e.DeletedBy = session.UserID
		}
	}
	return tx.CreateInBatches(entries, 100).Error
}

// Take gives entries to one caller only, who has to do the rest in the same transaction. It leaves out those that somebody else has taken.
func Take(tx *gorm.DB, ids ...uint) (taken []Entry, err error) {
	// In their order, or two callers could wait for each other.
	inOrder := tx.Model(&Entry{}).Select("id").Where("id IN ?", ids).Order("id").Clauses(clause.Locking{Strength: "UPDATE"})
	return taken, tx.Clauses(clause.Returning{}).Where("id IN (?)", inOrder).Delete(&taken).Error
}

func Find(db *gorm.DB, id uint) (*Entry, error) {
	var e Entry
	return &e, lookup.First(db, &e, id)
}

// Kept is why something could not be deleted for good.
type Kept struct {
	Title string
	Err   error
}

func (k *Kept) Error() string {
	return fmt.Sprintf("“%s” stays in the trash bin: %v", k.Title, k.Err)
}
func (k *Kept) Unwrap() error { return k.Err }

// atOnce is how many things go in one transaction, with the pages below them. Nobody else can save anything in SQLite as long.
const atOnce = 100

// Empty lets remove delete for good what the entries are about that which selects, and the entries along with it. remove gets many of one
// kind at once, and returns how many of them were still there. If it refuses them, because something has to stay, they go one by one. Empty
// returns how many there were. The error has a Kept for each of the others.
func Empty(ctx context.Context, db *gorm.DB, which func(q *gorm.DB) *gorm.DB, remove func(ctx context.Context, kind string, ids []uint) (int64, error)) (n int64, err error) {
	var entries []Entry
	if err := which(db.WithContext(ctx).Model(&Entry{})).Order("kind, id").Find(&entries).Error; err != nil {
		return 0, err
	}
	try := func(some []Entry) error {
		ids := make([]uint, len(some))
		for i, e := range some {
			ids[i] = e.ID
		}
		gone, err := remove(ctx, some[0].Kind, ids)
		n += gone
		return err
	}
	var alone []Entry // these go one by one
	for _, some := range portions(entries) {
		if len(some) == 1 || ctx.Err() == nil && try(some) != nil {
			alone = append(alone, some...)
		}
	}
	// In the order in which they were deleted, because the first may still refer to the next one.
	slices.SortFunc(alone, func(a, b Entry) int { return cmp.Compare(a.ID, b.ID) })
	var failed []error
	for _, e := range alone {
		if ctx.Err() != nil {
			break
		}
		if err := try([]Entry{e}); err != nil {
			failed = append(failed, &Kept{e.Title, err})
		}
	}
	return n, errors.Join(append(failed, ctx.Err())...)
}

// portions cuts entries into lists of one kind, each for one transaction.
func portions(entries []Entry) (all [][]Entry) {
	size := 0
	for i, e := range entries {
		size += 1 + e.Below
		if i == 0 || e.Kind != entries[i-1].Kind || size > atOnce {
			all, size = append(all, nil), 1+e.Below
		}
		all[len(all)-1] = append(all[len(all)-1], e)
	}
	return all
}
