package page

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/seo"
	"gotail.org/internal/logs"
	"gotail.org/internal/samejson"
	"gotail.org/internal/stored"
)

// pageDraft holds the unpublished changes of a page, apart from the row visitors see.
type pageDraft struct {
	PageID    uint   `gorm:"primaryKey;autoIncrement:false"`
	Slug      string `gorm:"index"` // no other page may take it, see checkPathFree
	Data      string `gorm:"type:text;not null"`
	UpdatedAt time.Time
}

func (pageDraft) TableName() string { return "gotail_page_drafts" }

// pageContent is everything an editor can change on a page.
type pageContent struct {
	Title  string
	Slug   string
	SEO    seo.SEOFields
	Fields map[string]stored.Value
}

// storedValue is what the database would store for a field. JSON would lose what a page type
// leaves out of its own.
func storedValue(ctx context.Context, f *schema.Field, row any) (stored.Value, error) {
	v, _ := f.ValueOf(ctx, reflect.ValueOf(row).Elem())
	v, err := driver.DefaultParameterConverter.ConvertValue(v)
	if err != nil {
		return stored.Value{}, err
	}
	if stored.IsJSON(f) {
		raw, _ := v.([]byte)
		if text, ok := v.(string); ok {
			raw = []byte(text)
		}
		if same, err := samejson.Canonical(raw); err == nil {
			v = string(same)
		}
		return stored.OfJSON(v)
	}
	if t, ok := v.(time.Time); ok {
		v = t.Truncate(time.Microsecond) // PostgreSQL keeps no more
	}
	return stored.Of(v)
}

func (c pageContent) equal(o pageContent) bool {
	return c.Title == o.Title && c.Slug == o.Slug && reflect.DeepEqual(c.SEO, o.SEO) &&
		maps.EqualFunc(c.Fields, o.Fields, stored.Value.Equal)
}

func contentOf(ctx context.Context, db *gorm.DB, p PageInterface) (pageContent, error) {
	base := p.GetBasePage()
	c := pageContent{Title: base.Title, Slug: base.Slug, SEO: base.SEOFields}
	_, row, fields, err := extrasFields(db, p)
	if err != nil || row == nil {
		return c, err
	}
	c.Fields = make(map[string]stored.Value, len(fields))
	for _, f := range fields {
		if c.Fields[f.DBName], err = storedValue(ctx, f, row); err != nil {
			return c, fmt.Errorf("page: %s field %q: %w", p.ContentType(), f.Name, err)
		}
	}
	return c, nil
}

// apply writes c over p's content. A field that c does not have keeps its value.
func (c pageContent) apply(ctx context.Context, db *gorm.DB, p PageInterface) error {
	base := p.GetBasePage()
	base.Title, base.Slug, base.SEOFields = c.Title, c.Slug, c.SEO
	m, row, fields, err := extrasFields(db, p)
	if err != nil || row == nil {
		return err
	}
	rv := reflect.ValueOf(row).Elem()
	for _, f := range fields {
		value, ok := c.Fields[f.DBName]
		if !ok {
			continue
		}
		if err := value.SetOn(ctx, f, rv); err != nil {
			// The field has another type now. The draft must still open.
			logs.Default().Warn("gotail page: a draft value no longer fits its field",
				"page", base.ID, "field", f.Name, "error", err)
		}
	}
	m.copyTo(p, row)
	return nil
}

// extrasFields returns an extras row holding p's own fields, and its columns. The row is
// nil for a type without fields of its own.
func extrasFields(db *gorm.DB, p PageInterface) (*extrasModel, any, []*schema.Field, error) {
	m, ok := lookupExtras(p.ContentType())
	if !ok {
		return nil, nil, nil, nil
	}
	row := m.newRow(p, false)
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(row); err != nil {
		return nil, nil, nil, fmt.Errorf("page: reading the fields of %s: %w", p.ContentType(), err)
	}
	fields := make([]*schema.Field, 0, len(stmt.Schema.Fields))
	for _, f := range stmt.Schema.Fields {
		if f.DBName != "" && f.Name != "BaseID" {
			fields = append(fields, f)
		}
	}
	return m, row, fields, nil
}

// GetDraft loads a page as its editors see it: with its unpublished changes, if any. A draft may be
// unfinished: Validate of a StreamField tells what is missing.
func (s *Store) GetDraft(ctx context.Context, id uint) (PageInterface, error) {
	base, err := s.GetPage(ctx, id)
	if err != nil {
		return nil, err
	}
	return draftOf(ctx, s.db.WithContext(ctx), base)
}

func draftOf(ctx context.Context, db *gorm.DB, base *BasePage) (PageInterface, error) {
	var found []pageDraft
	if err := db.Where("page_id = ?", base.ID).Limit(1).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("page: reading the draft of page %d: %w", base.ID, err)
	}
	if len(found) == 0 {
		return MaterializePage(ctx, db, base)
	}
	return withContent(ctx, db, base, found[0].Data)
}

// withContent is the page base with other content, as it was stored beside it.
func withContent(ctx context.Context, db *gorm.DB, base *BasePage, data string) (PageInterface, error) {
	p, err := MaterializePage(ctx, db, base)
	if err != nil {
		return nil, err
	}
	return p, setContent(ctx, db, p, data)
}

func setContent(ctx context.Context, db *gorm.DB, p PageInterface, data string) error {
	var c pageContent
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return fmt.Errorf("page: reading the content beside page %d: %w", p.GetBasePage().ID, err)
	}
	return c.apply(ctx, db, p)
}

// saveDraft stores p's content beside the live page existing, or drops the draft when the
// two are the same.
func saveDraft(ctx context.Context, tx *gorm.DB, existing *BasePage, p PageInterface) error {
	base := p.GetBasePage()
	if base.Slug != existing.Slug {
		if err := checkPathFree(tx, parentPathOf(existing.Path).ChildPath(base.Slug), existing.ID); err != nil {
			return err
		}
	}
	live, err := MaterializePage(ctx, tx, existing)
	if err != nil {
		return err
	}
	published, err := contentOf(ctx, tx, live)
	if err != nil {
		return err
	}
	edited, err := contentOf(ctx, tx, p)
	if err != nil {
		return err
	}
	if base.HasUnpublishedChanges, err = edited.storeBeside(tx, base.ID, published); err != nil {
		return err
	}
	if base.HasUnpublishedChanges {
		if err := checkUnique(ctx, tx, p); err != nil {
			return err
		}
	}
	// UpdateColumn, because a draft does not change when the live page was last updated.
	return tx.Model(&BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("has_unpublished_changes", base.HasUnpublishedChanges).Error
}

// storeBeside makes c the draft of a page that has the content now, or drops the draft when the two are the same. What only
// another version of the type has stays in the draft: the program may have gone back to an older one for a while.
func (c pageContent) storeBeside(tx *gorm.DB, id uint, now pageContent) (isDraft bool, err error) {
	if err := c.keepOthers(tx, id); err != nil {
		return false, err
	}
	if c.equal(now) {
		return false, deleteDrafts(tx, id)
	}
	data, err := json.Marshal(c)
	if err != nil {
		return false, fmt.Errorf("page: storing the draft of page %d: %w", id, err)
	}
	return true, tx.Save(&pageDraft{PageID: id, Slug: c.Slug, Data: string(data)}).Error
}

// keepOthers takes over from the stored draft what only another version of the type has.
func (c *pageContent) keepOthers(tx *gorm.DB, id uint) error {
	var before []pageDraft
	if err := tx.Where("page_id = ?", id).Limit(1).Find(&before).Error; err != nil || len(before) == 0 {
		return err
	}
	var stored pageContent
	if err := json.Unmarshal([]byte(before[0].Data), &stored); err != nil {
		return fmt.Errorf("page: reading the draft of page %d: %w", id, err)
	}
	if stored.Fields != nil {
		maps.Copy(stored.Fields, c.Fields)
		c.Fields = stored.Fields
	}
	return nil
}

// publishUnknown stores what the draft of p has for fields that only another version of the type knows. While the programs of a site are
// replaced one after the other, an old one may publish the page that somebody has planned with the new one.
func publishUnknown(ctx context.Context, tx *gorm.DB, p PageInterface) error {
	draft, id := pageContent{}, p.GetBasePage().ID
	if err := draft.keepOthers(tx, id); err != nil {
		return err
	}
	known, err := contentOf(ctx, tx, p)
	if err != nil {
		return err
	}
	table := extrasTable(p.ContentType())
	columns, err := storedColumns(tx, table)
	if err != nil {
		return err
	}
	unknown := map[string]any{}
	for _, name := range columns {
		value, isDrafted := draft.Fields[name]
		if _, isKnown := known.Fields[name]; isKnown || !isDrafted {
			continue
		}
		unknown[name] = value.Any()
		if value.JSON != nil && tx.Dialector.Name() == "sqlite" {
			unknown[name] = []byte(*value.JSON) // a json.RawMessage can be read from nothing else there
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	store := func(change func(tx *gorm.DB) *gorm.DB) error { // PostgreSQL goes on only after a savepoint
		return tx.Transaction(func(tx *gorm.DB) error { return change(tx.Table(table)).Error })
	}
	var rows int64
	if err := tx.Table(table).Where("base_id = ?", id).Count(&rows).Error; err != nil {
		return err
	}
	if rows == 0 { // the type has no fields of its own yet in this program, which has made the page
		all := maps.Clone(unknown)
		all["base_id"] = id
		if store(func(tx *gorm.DB) *gorm.DB { return tx.Create(all) }) == nil {
			return nil
		}
		if err := store(func(tx *gorm.DB) *gorm.DB { return tx.Create(map[string]any{"base_id": id}) }); err != nil {
			logs.For(ctx).Warn("gotail page: the fields that only another version of the program knows could not be published", "page", id, "error", err)
			return nil
		}
	}
	for name, value := range unknown {
		if err := store(func(tx *gorm.DB) *gorm.DB { return tx.Where("base_id = ?", id).UpdateColumn(name, value) }); err != nil {
			logs.For(ctx).Warn("gotail page: a draft value no longer fits its column", "page", id, "column", name, "error", err)
		}
	}
	return nil
}

func deleteDrafts(tx *gorm.DB, ids any) error {
	return tx.Where("page_id IN (?)", ids).Delete(&pageDraft{}).Error
}
