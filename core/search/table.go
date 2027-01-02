package search

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"reflect"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/media"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/txctx"
)

// table is content with a table of its own: the images, the documents, the snippets of one type, or a setting.
type table struct {
	key       string // the type of its entries
	model     any
	entry     func(row any) Entry // an empty one if the row has no text
	isSetting bool                // which has one row, whatever its ID is
}

func images() table {
	return table{key: MediaImageKey, model: media.NewImage(), entry: func(row any) Entry { return ImageEntry(row.(media.ImageModel)) }}
}

func documents() table {
	return table{key: MediaDocumentKey, model: media.NewDocument(), entry: func(row any) Entry { return DocumentEntry(row.(media.DocumentModel)) }}
}

func snippets(reg *snippet.Registration) table {
	return table{key: SnippetKey(reg.Proto.TableName()), model: reg.New(), entry: func(row any) Entry {
		e, _ := SnippetEntry(reg, row)
		return e
	}}
}

func settings(reg *setting.Registration) table {
	return table{key: SettingKey(reg.Proto.TableName()), model: reg.New(), isSetting: true, entry: func(row any) Entry {
		e, _ := SettingEntry(reg, row)
		return e
	}}
}

// tableOf is that of a registered snippet or setting, or of the library.
func tableOf(name string) (t table, ok bool) {
	if reg, ok := snippet.LookupSnippet(name); ok {
		return snippets(reg), true
	}
	if reg, ok := setting.LookupSetting(name); ok {
		return settings(reg), true
	}
	switch name {
	case media.ImageTable():
		return images(), true
	case media.DocumentTable():
		return documents(), true
	}
	return table{}, false
}

func tables() (all []table) {
	for _, reg := range snippet.AllSnippets() {
		all = append(all, snippets(reg))
	}
	for _, reg := range setting.AllSettings() {
		all = append(all, settings(reg))
	}
	return append(all, images(), documents())
}

// read calls do with the entries of the rows with these IDs, or of all rows, some at a time.
func (t table) read(db *gorm.DB, ids []uint, do func(entries []Entry)) error {
	changed, err := t.changedAt(db)
	if err != nil {
		return err
	}
	q := db.Model(t.model)
	if t.isSetting {
		q = q.Limit(1)
	} else if ids != nil {
		q = q.Where(ids)
	}
	rows := reflect.New(reflect.SliceOf(reflect.TypeOf(t.model).Elem()))
	err = q.FindInBatches(rows.Interface(), 200, func(*gorm.DB, int) error {
		var entries []Entry
		for i := range rows.Elem().Len() {
			row := rows.Elem().Index(i)
			e := t.entry(row.Addr().Interface())
			if e.isEmpty() {
				continue
			}
			if changed != nil {
				value, _ := changed.ValueOf(db.Statement.Context, row)
				at, _ := value.(time.Time) // NULL, if there is none
				e.state = at.UnixMicro()
			} else {
				e.state = int64(crc32.ChecksumIEEE([]byte(e.Title + "\n" + e.Body)))
			}
			entries = append(entries, e)
		}
		do(entries)
		return nil
	}).Error
	if err != nil {
		return fmt.Errorf("search: reading %s: %w", t.key, err)
	}
	return nil
}

// changedAt is the field with the time of the last change, or nil. The state of an entry is a sum of its text then.
func (t table) changedAt(db *gorm.DB) (*schema.Field, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(t.model); err != nil {
		return nil, fmt.Errorf("search: %s: %w", t.key, err)
	}
	f := stmt.Schema.LookUpField("UpdatedAt")
	if t.isSetting || f == nil || f.DBName == "" || f.FieldType != reflect.TypeFor[time.Time]() {
		return nil, nil
	}
	return f, nil
}

// stored lists the rows as the index has them if it is right, but without their texts. When the type does not say when a row
// was changed, it has to read these. Then there can be rows and an error, about one that panics.
func (t table) stored(db *gorm.DB) (rows []ContentIndex, err error) {
	changed, err := t.changedAt(db)
	if err != nil {
		return nil, unread{err}
	}
	if changed == nil {
		add := func(some []uint) error {
			var these []ContentIndex
			err := t.read(db, some, func(entries []Entry) {
				for _, e := range entries {
					these = append(these, ContentIndex{ContentType: t.key, ObjectID: e.ID, State: e.state})
				}
			})
			if err != nil {
				return unread{err}
			}
			rows = append(rows, these...)
			return nil
		}
		err, isPanic := survive(func() error { return add(nil) }) // all of them
		if isPanic && !t.isSetting {
			var ids []uint
			if err := db.Model(t.model).Select("?", clause.PrimaryColumn).Find(&ids).Error; err != nil {
				return nil, unread{fmt.Errorf("search: listing %s: %w", t.key, err)}
			}
			err = inPortions(ids, add)
		}
		return rows, err
	}
	if err := db.Model(t.model).Select("? AS object_id, ? AS updated_at", clause.PrimaryColumn, clause.Column{Name: changed.DBName}).Find(&rows).Error; err != nil {
		return nil, unread{fmt.Errorf("search: listing %s: %w", t.key, err)}
	}
	for i, row := range rows {
		rows[i].ContentType, rows[i].State = t.key, row.UpdatedAt.UnixMicro()
	}
	return rows, nil
}

// indexRows indexes the rows of t with these IDs, and removes those that are gone or have no text. Somebody else may save such a row after we
// have read it, and have the newer text in the index before we write the older one. So it reads them again, until it has written what is there.
func (x *Indexer) indexRows(ctx context.Context, t table, ids ...uint) error {
	return inPortions(ids, func(some []uint) error {
		var failed []error
		var written map[uint]Entry
		for range 5 {
			stored := make(map[uint]Entry, len(some))
			err := t.read(txctx.From(ctx, x.db), some, func(entries []Entry) {
				for _, e := range entries {
					stored[e.ID] = e
				}
			})
			if err != nil {
				return errors.Join(append(failed, unread{err})...)
			}
			var changed []Entry
			var gone []uint
			for _, id := range slices.Compact(slices.Sorted(slices.Values(some))) {
				e, isThere := stored[id]
				if was, wasThere := written[id]; written != nil && e == was && isThere == wasThere {
					continue
				}
				if isThere {
					changed = append(changed, e)
				} else {
					gone = append(gone, id)
				}
			}
			if len(changed) > 0 {
				failed = append(failed, x.Index(ctx, changed...))
			}
			if len(gone) > 0 {
				failed = append(failed, x.Remove(ctx, t.key, gone...))
			}
			if len(changed)+len(gone) == 0 {
				break
			}
			written = stored
		}
		return errors.Join(failed...)
	})
}
