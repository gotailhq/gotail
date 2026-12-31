package admin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/lookup"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/trash"
	"gotail.org/internal/unique"
)

// A snippet goes to the trash bin when its type has a gorm.DeletedAt, as with GORM. Any other is gone right away. The code of a project
// deletes snippets and brings them back without GoTail, so the list of the trash bin catches up with that.

// deletedAtOf is that field, or nil when there is no trash bin for this type.
func (s *Server) deletedAtOf(reg *snippet.Registration) *schema.Field {
	if !s.hasTrash {
		return nil
	}
	return trash.FieldOf(s.DB, reg.Proto)
}

// deletedRows are those that are in the trash bin.
func deletedRows(db *gorm.DB, reg *snippet.Registration, field *schema.Field) *gorm.DB {
	return db.Unscoped().Model(reg.New()).Where("? IS NOT NULL", clause.Column{Table: clause.CurrentTable, Name: field.DBName})
}

// deleteSnippet puts a snippet into the trash bin, or deletes it with its history. Of two deletions at once the second finds nothing.
func (s *Server) deleteSnippet(ctx context.Context, reg *snippet.Registration, inst any) error {
	kind, id, field := snippetContentType(reg.Proto.TableName()), reg.ID(inst), s.deletedAtOf(reg)
	return rowlock.ByID(s.DB.WithContext(ctx), inst, id, func(tx *gorm.DB) error {
		from := tx
		if !s.hasTrash { // or a row with a DeletedAt would stay for ever, and nobody could have its name
			from = tx.Unscoped()
		}
		deleted := from.Delete(inst)
		if err := cleancommit.ErrorOf(deleted); err != nil {
			return err
		}
		if deleted.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if field == nil {
			return versioning.NewStore(tx).Forget(ctx, kind, id)
		}
		// Code may have brought it back since it was deleted the last time, and nobody has looked at the trash bin.
		if err := tx.Where("kind = ? AND object_id = ?", kind, id).Delete(&trash.Entry{}).Error; err != nil {
			return err
		}
		return trash.Put(ctx, tx, &trash.Entry{Kind: kind, ObjectID: id, Title: snippetTitle(reg, inst), DeletedAt: timeIn(ctx, field, inst).UTC()})
	})
}

func timeIn(ctx context.Context, field *schema.Field, inst any) time.Time {
	v, _ := field.ValueOf(ctx, reflect.ValueOf(inst).Elem())
	at, _ := v.(gorm.DeletedAt)
	return at.Time
}

func (s *Server) restoreTrashedSnippet(ctx context.Context, reg *snippet.Registration, e *trash.Entry) error {
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		taken, err := trash.Take(tx, e.ID)
		if err != nil {
			return err
		}
		inst, field := reg.New(), s.deletedAtOf(reg)
		if field == nil {
			return gorm.ErrRecordNotFound
		}
		if err := lookup.First(tx.Unscoped(), inst, taken.ObjectID); err != nil {
			return err
		}
		if err := unique.Check(tx, inst, "entry"); err != nil { // a value may be somebody else's by now
			return err
		}
		return tx.Unscoped().Model(inst).UpdateColumn(field.DBName, nil).Error
	})
	if err != nil {
		return err
	}
	inst, err := s.snippetInstance(ctx, reg, e.ObjectID)
	if err != nil {
		return err
	}
	s.searchSnippet(ctx, reg.Proto.TableName(), e.ObjectID)
	hooks.Fire(ctx, hooks.HookAfterSave, inst)
	return nil
}

// deleteForGood deletes what is in the trash bin, with its history.
func (s *Server) deleteForGood(ctx context.Context, e *trash.Entry) error {
	switch e.Kind {
	case trash.Page:
		return s.Pages.DeleteTrashed(ctx, e.ID)
	case trash.Image, trash.Document:
		return s.Media.DeleteTrashed(ctx, e.ID)
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := trash.Take(tx, e.ID); err != nil {
			return err
		}
		if err := versioning.NewStore(tx).Forget(ctx, e.Kind, e.ObjectID); err != nil {
			return err
		}
		reg, ok := trashedSnippet(e.Kind)
		if !ok {
			return nil // the project does not have this type any more
		}
		field, inst := trash.FieldOf(tx, reg.Proto), reg.New()
		if field == nil {
			return nil
		}
		err := lookup.First(deletedRows(tx, reg, field), inst, e.ObjectID)
		if errors.Is(err, gorm.ErrRecordNotFound) { // the code of the project was faster
			return nil
		}
		if err != nil {
			return err
		}
		// GORM has called the methods of the model, such as AfterDelete, when somebody deleted it.
		return cleancommit.ErrorOf(tx.Session(&gorm.Session{SkipHooks: true}).Unscoped().Delete(inst))
	})
}

// noteDeleted brings the list of the trash bin in line with the tables.
func (s *Server) noteDeleted(ctx context.Context) error {
	for _, reg := range snippet.AllSnippets() {
		if field := s.deletedAtOf(reg); field != nil {
			if err := s.noteDeletedIn(ctx, reg, field); err != nil {
				return fmt.Errorf("looking for deleted entries in %s: %w", reg.Proto.TableName(), err)
			}
		}
	}
	return nil
}

func (s *Server) noteDeletedIn(ctx context.Context, reg *snippet.Registration, field *schema.Field) error {
	kind, key := snippetContentType(reg.Proto.TableName()), field.Schema.PrioritizedPrimaryField.DBName
	listed := func(db *gorm.DB) *gorm.DB { return db.Model(&trash.Entry{}).Where("kind = ?", kind) }
	back := func(db *gorm.DB) *gorm.DB {
		return listed(db).Where("object_id NOT IN (?)", deletedRows(db, reg, field).Select(key))
	}
	fresh := func(db *gorm.DB) *gorm.DB {
		days := s.TrashDays
		if days <= 0 { // it may stay in the trash bin for good
			days = 30
		}
		// What the project has deleted long before it had GoTail is not ours to remove.
		return deletedRows(db, reg, field).Where("? NOT IN (?)", clause.Column{Table: clause.CurrentTable, Name: key}, listed(db).Select("object_id")).
			Where("? > ?", clause.Column{Table: clause.CurrentTable, Name: field.DBName}, time.Now().AddDate(0, 0, -days))
	}
	var isBack, isFresh int64
	if err := errors.Join(back(s.DB.WithContext(ctx)).Count(&isBack).Error, fresh(s.DB.WithContext(ctx)).Count(&isFresh).Error); err != nil || isBack+isFresh == 0 {
		return err
	}
	return rowlock.Table(s.DB.WithContext(ctx), &trash.Entry{}, func(tx *gorm.DB) error { // or two of these would note the same
		if err := back(tx).Delete(&trash.Entry{}).Error; err != nil {
			return err
		}
		for {
			rows := reflect.New(reflect.SliceOf(reflect.TypeOf(reg.New())))
			if err := fresh(tx).Order(clause.OrderByColumn{Column: clause.Column{Name: field.DBName}}).Limit(500).Find(rows.Interface()).Error; err != nil || rows.Elem().Len() == 0 {
				return err
			}
			now := time.Now().UTC()
			var entries []*trash.Entry
			for i := range rows.Elem().Len() {
				inst := rows.Elem().Index(i).Interface()
				e := &trash.Entry{Kind: kind, ObjectID: reg.ID(inst), Title: snippetTitle(reg, inst), DeletedAt: timeIn(ctx, field, inst).UTC()}
				if now.Sub(e.DeletedAt) > 24*time.Hour { // nobody has ever seen it in the trash bin
					e.DeletedAt = now
				}
				entries = append(entries, e)
			}
			if err := tx.CreateInBatches(entries, 100).Error; err != nil { // nobody knows who it was
				return err
			}
		}
	})
}

// EmptyTrash deletes for good what which selects. It returns how many there were.
func (s *Server) EmptyTrash(ctx context.Context, which func(q *gorm.DB) *gorm.DB) (int64, error) {
	if err := s.noteDeleted(ctx); err != nil {
		return 0, err
	}
	return trash.Empty(ctx, s.DB, which, s.deleteForGood)
}

// inTrashBin gives the title of a row like item that is in the trash bin.
func inTrashBin(db *gorm.DB, item any) func(id uint) string {
	return func(id uint) string {
		var titles []string
		if s, ok := item.(snippet.SnippetInterface); ok {
			_ = db.Session(&gorm.Session{NewDB: true}).Model(&trash.Entry{}).Where("kind = ? AND object_id = ?", snippetContentType(s.TableName()), id).Limit(1).Pluck("title", &titles)
		}
		if len(titles) == 0 {
			return ""
		}
		return titles[0]
	}
}
