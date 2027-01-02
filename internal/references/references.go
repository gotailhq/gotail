// Package references keeps one table for all lists of a project: story 3 has 7 in authors, and "News" in topics. The list itself stays where
// it is, with its order. This is only the index for it, as at the end of a book, or the database would have to read every story to find those
// of one author. It is written together with the row, and can be made anew at any time.
package references

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/cleancommit"
	"gotail.org/internal/formfield"
	"gotail.org/internal/instead"
)

// Reference is one value in one list. The key finds the lines of a row, and the index the rows with a value. Both have everything, or SQLite
// takes the wrong one.
type Reference struct {
	OwnerTable string `gorm:"primaryKey;index:idx_gotail_references_value,priority:3"`
	OwnerID    uint   `gorm:"primaryKey;autoIncrement:false;index:idx_gotail_references_value,priority:4"`
	Field      string `gorm:"primaryKey;index:idx_gotail_references_value,priority:2"` // its column
	Value      string `gorm:"primaryKey;index:idx_gotail_references_value,priority:1"` // of a choice, or the ID of what it refers to
}

const table = "gotail_references"

func (Reference) TableName() string { return table }

// Lists are the fields of one model that have several values.
type Lists struct {
	Owner  string // the table that a query names, which is the same for all types of pages
	Table  string // where the lists are
	model  reflect.Type
	key    *schema.Field
	fields []*schema.Field
}

// ListsOf returns nil for a model without any.
func ListsOf(db *gorm.DB, model any, name, owner string) (*Lists, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.ParseWithSpecialTableName(model, name); err != nil {
		return nil, err
	}
	l := &Lists{Owner: cmp.Or(owner, stmt.Schema.Table), Table: stmt.Schema.Table, model: stmt.Schema.ModelType, key: stmt.Schema.PrioritizedPrimaryField}
	for _, f := range stmt.Schema.Fields {
		if f.DBName != "" && formfield.IsList(f.FieldType) {
			l.fields = append(l.fields, f)
		}
	}
	if len(l.fields) == 0 || l.key == nil {
		return nil, nil
	}
	return l, nil
}

const atOnce = 500 // a statement holds a limited number of values

// Write brings the table in step with the rows that have these IDs. tx is the transaction that has changed them.
func (l *Lists) Write(tx *gorm.DB, ids []uint) error {
	for some := range slices.Chunk(slices.Compact(slices.Sorted(slices.Values(ids))), atOnce) {
		columns := []string{l.key.DBName}
		for _, f := range l.fields {
			columns = append(columns, f.DBName)
		}
		rows := reflect.New(reflect.SliceOf(l.model))
		// With Unscoped: what is in the trash bin keeps its lines, for when it comes back.
		if err := tx.Session(&gorm.Session{SkipHooks: true}).Table(l.Table).Unscoped().Select(columns).Where(l.key.DBName+" IN ?", some).Find(rows.Interface()).Error; err != nil {
			return fmt.Errorf("references: reading %s: %w", l.Table, err)
		}
		var there []Reference
		if err := tx.Where("owner_table = ? AND owner_id IN ?", l.Owner, some).Find(&there).Error; err != nil {
			return fmt.Errorf("references: %w", err)
		}
		left := map[Reference]bool{}
		for _, r := range there {
			left[r] = true
		}
		var added []Reference
		for i := range rows.Elem().Len() {
			for _, r := range l.of(tx.Statement.Context, rows.Elem().Index(i)) {
				if _, isThere := left[r]; !isThere {
					added = append(added, r)
				}
				left[r] = false
			}
		}
		for r, isGone := range left {
			if isGone {
				if err := tx.Delete(&r).Error; err != nil {
					return fmt.Errorf("references: %w", err)
				}
			}
		}
		if err := write(tx, added); err != nil {
			return err
		}
	}
	return nil
}

func write(tx *gorm.DB, added []Reference) error {
	if len(added) == 0 {
		return nil
	}
	if err := tx.CreateInBatches(&added, 2*atOnce).Error; err != nil {
		return fmt.Errorf("references: %w", err)
	}
	return nil
}

func (l *Lists) of(ctx context.Context, row reflect.Value) (all []Reference) {
	id, _ := l.key.ValueOf(ctx, row)
	v := reflect.ValueOf(id)
	if !v.CanConvert(reflect.TypeFor[uint]()) {
		return nil
	}
	seen := map[Reference]bool{}
	for _, f := range l.fields {
		list := f.ReflectValueOf(ctx, row)
		for i := range list.Len() {
			r := Reference{l.Owner, uint(v.Convert(reflect.TypeFor[uint]()).Uint()), f.DBName, formfield.ChoiceValue(list.Index(i))}
			if !seen[r] {
				seen[r], all = true, append(all, r)
			}
		}
	}
	return all
}

// Book is the plugin of GORM that writes the table, and that finds things by it.
type Book struct {
	db       *gorm.DB
	idsOf    func(db *gorm.DB) []uint // what a statement on a registered table has changed
	targetOf func(t reflect.Type) string
	known    atomic.Pointer[known]
}

type known struct {
	byTable map[string]*Lists
	owners  map[string][]*Lists
}

func (*Book) Name() string { return "gotail:references" }

func (b *Book) Initialize(db *gorm.DB) error {
	on, name := db.Callback(), b.Name()
	return errors.Join( // in the transaction of the save
		on.Create().After("gorm:create").Register(name, b.changed),
		on.Update().After("gorm:update").Register(name, b.changed),
		on.Delete().After("gorm:delete").Register(name, b.changed),
		on.Query().Before("*").Register(name+":find", b.find),
		on.Row().Before("*").Register(name+":find", b.find),
		on.Update().Before("*").Register(name+":find", b.find),
		on.Delete().Before("*").Register(name+":find", b.find),
	)
}

// Use returns the book of db and of all handles that come from it. idsOf says which rows of a registered table a statement has changed, and
// targetOf to which table a type refers.
func Use(db *gorm.DB, idsOf func(db *gorm.DB) []uint, targetOf func(t reflect.Type) string) (*Book, error) {
	if b, ok := db.Plugins[(*Book)(nil).Name()].(*Book); ok {
		return b, nil
	}
	b := &Book{db: db, idsOf: idsOf, targetOf: targetOf}
	b.known.Store(&known{})
	return b, db.Use(b)
}

// Know tells the book about the lists of the project. It writes nothing and finds nothing before that.
func (b *Book) Know(all []*Lists) {
	k := &known{byTable: map[string]*Lists{}, owners: map[string][]*Lists{}}
	for _, l := range all {
		k.byTable[l.Table] = l
		k.owners[l.Owner] = append(k.owners[l.Owner], l)
	}
	b.known.Store(k)
}

// changed comes after every statement that writes rows with a list. GoTail stores pages, accounts and files with statements of its own: these
// come here, and not the one of the project that they stand for.
func (b *Book) changed(db *gorm.DB) {
	stmt := db.Statement
	l := b.known.Load().byTable[stmt.Table]
	if l == nil || db.Error != nil || db.DryRun || db.RowsAffected == 0 || cleancommit.IsCounted(db) {
		return
	}
	if rows, isNew := l.newRows(stmt); isNew {
		_ = db.AddError(write(instead.Handle(stmt), rows))
		return
	}
	var ids []uint
	if k := stmt.ReflectValue.Kind(); stmt.Schema != nil && (k == reflect.Struct || k == reflect.Slice || k == reflect.Array) {
		for row := range instead.RowsOf(stmt) {
			if row.Kind() != reflect.Struct || row.Type() != stmt.Schema.ModelType {
				break
			}
			if id, isZero := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, row); !isZero {
				if v := reflect.ValueOf(id); v.CanConvert(reflect.TypeFor[uint]()) {
					ids = append(ids, uint(v.Convert(reflect.TypeFor[uint]()).Uint()))
				}
			}
		}
	}
	ids = append(ids, b.idsOf(db)...)
	if len(ids) > 0 {
		_ = db.AddError(l.Write(instead.Handle(stmt), ids))
	}
}

// newRows has the lines for a Create of whole rows, which nobody has to read again. isNew is false for any other statement.
func (l *Lists) newRows(stmt *gorm.Statement) (all []Reference, isNew bool) {
	_, isCreate := stmt.Clauses["VALUES"]
	_, mayBeThere := stmt.Clauses["ON CONFLICT"]
	omits := slices.DeleteFunc(slices.Clone(stmt.Omits), func(name string) bool { return name == clause.Associations })
	if k := stmt.ReflectValue.Kind(); !isCreate || mayBeThere || len(stmt.Selects)+len(omits) > 0 || stmt.Schema == nil || stmt.Schema.ModelType != l.model || k != reflect.Struct && k != reflect.Slice {
		return nil, false
	}
	for row := range instead.RowsOf(stmt) {
		if !row.IsValid() || row.Type() != l.model {
			return nil, false
		}
		all = append(all, l.of(stmt.Context, row)...)
	}
	return all, true
}

// built is in the place of a table for the line that says of which lists the table was made.
const built = "gotail:built"

// Fill makes the table anew when the project has other lists than before.
func (b *Book) Fill(ctx context.Context) error {
	sum := fnv.New64a()
	k := b.known.Load()
	for _, name := range slices.Sorted(maps.Keys(k.byTable)) {
		for _, f := range k.byTable[name].fields {
			_, _ = fmt.Fprintln(sum, name, k.byTable[name].Owner, f.DBName, f.FieldType)
		}
	}
	mark, n := Reference{OwnerTable: built, Value: fmt.Sprintf("%x", sum.Sum64())}, int64(0)
	db := b.db.WithContext(ctx)
	if err := db.Model(&Reference{}).Where("owner_table = ? AND value = ?", built, mark.Value).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	if err := b.Refresh(ctx); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Where("owner_table = ?", built).Delete(&Reference{}).Error, tx.Create(&mark).Error)
	})
}

// Refresh puts right what somebody has changed without GORM, or with a program that knows nothing of GoTail. It also takes out the lines of
// pages that are deleted for good. They do no harm until then, because no other page ever gets the same ID.
func (b *Book) Refresh(ctx context.Context) error {
	db, k := b.db.WithContext(ctx), b.known.Load()
	var failed []error
	var owners []string
	for owner, all := range k.owners {
		owners = append(owners, owner)
		var ids []string
		var args []any
		for _, l := range all {
			ids = append(ids, "SELECT "+db.Statement.Quote(l.key.DBName)+" FROM "+db.Statement.Quote(l.Table))
			failed = append(failed, l.refresh(db))
		}
		args = append(args, owner)
		gone := db.Where("owner_table = ? AND owner_id NOT IN ("+strings.Join(ids, " UNION ALL ")+")", args...)
		failed = append(failed, gone.Delete(&Reference{}).Error)
	}
	failed = append(failed, db.Where("owner_table NOT IN ?", append(owners, built)).Delete(&Reference{}).Error)
	return errors.Join(failed...)
}

func (l *Lists) refresh(db *gorm.DB) error {
	last := uint(0)
	for {
		var ids []uint
		key := db.Statement.Quote(l.key.DBName)
		if err := db.Table(l.Table).Where(key+" > ?", last).Order(key).Limit(atOnce).Pluck(key, &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		if err := l.Write(db, ids); err != nil {
			return err
		}
		last = ids[len(ids)-1]
	}
}
