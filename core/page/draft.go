package page

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/seo"
	"gotail.org/internal/logs"
	"gotail.org/internal/samejson"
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
	Fields map[string]columnValue
}

// columnValue is what the database would store for a field. Plain JSON would lose the
// fields and types that a page type leaves out of its own JSON.
type columnValue struct {
	Int   *int64     `json:",omitempty"`
	Float *float64   `json:",omitempty"`
	Bool  *bool      `json:",omitempty"`
	Text  *string    `json:",omitempty"`
	Bytes *[]byte    `json:",omitempty"`
	Time  *time.Time `json:",omitempty"`
}

func newColumnValue(ctx context.Context, f *schema.Field, row any) (columnValue, error) {
	v, _ := f.ValueOf(ctx, reflect.ValueOf(row).Elem())
	stored, err := driver.DefaultParameterConverter.ConvertValue(v)
	if err != nil {
		return columnValue{}, err
	}
	if strings.Contains(strings.ToLower(string(f.DataType)), "json") {
		raw, _ := stored.([]byte)
		if text, ok := stored.(string); ok {
			raw = []byte(text)
		}
		if same, err := samejson.Canonical(raw); err == nil {
			stored = string(same)
		}
	}
	switch x := stored.(type) {
	case nil:
		return columnValue{}, nil
	case int64:
		return columnValue{Int: &x}, nil
	case float64:
		return columnValue{Float: &x}, nil
	case bool:
		return columnValue{Bool: &x}, nil
	case string:
		return columnValue{Text: &x}, nil
	case []byte:
		return columnValue{Bytes: &x}, nil
	case time.Time:
		x = x.Truncate(time.Microsecond)
		if _, offset := x.Zone(); offset%60 != 0 { // of a year long ago; JSON would round it
			x = x.UTC()
		}
		return columnValue{Time: &x}, nil
	default:
		return columnValue{}, fmt.Errorf("unsupported type %T", stored)
	}
}

func (c columnValue) value() any {
	switch {
	case c.Int != nil:
		return *c.Int
	case c.Float != nil:
		return *c.Float
	case c.Bool != nil:
		return *c.Bool
	case c.Text != nil:
		return *c.Text
	case c.Bytes != nil:
		return *c.Bytes
	case c.Time != nil:
		return *c.Time
	default:
		return nil
	}
}

func (c columnValue) equal(o columnValue) bool {
	if c.Time != nil && o.Time != nil {
		return c.Time.Equal(*o.Time)
	}
	return reflect.DeepEqual(c, o)
}

func (c pageContent) equal(o pageContent) bool {
	return c.Title == o.Title && c.Slug == o.Slug && reflect.DeepEqual(c.SEO, o.SEO) &&
		maps.EqualFunc(c.Fields, o.Fields, columnValue.equal)
}

func contentOf(ctx context.Context, db *gorm.DB, p PageInterface) (pageContent, error) {
	base := p.GetBasePage()
	c := pageContent{Title: base.Title, Slug: base.Slug, SEO: base.SEOFields}
	_, row, fields, err := extrasFields(db, p)
	if err != nil || row == nil {
		return c, err
	}
	c.Fields = make(map[string]columnValue, len(fields))
	for _, f := range fields {
		if c.Fields[f.DBName], err = newColumnValue(ctx, f, row); err != nil {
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
		stored, ok := c.Fields[f.DBName]
		if !ok {
			continue
		}
		if f.Serializer != nil {
			err = f.Serializer.Scan(ctx, f, rv, stored.value())
		} else {
			err = f.Set(ctx, rv, stored.value())
		}
		if err != nil {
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
	row := m.newRow(p)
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

// GetDraft loads a page as its editors see it: with its unpublished changes, if any.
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
	base.HasUnpublishedChanges = !edited.equal(published)
	if base.HasUnpublishedChanges {
		if err := checkUnique(ctx, tx, p); err != nil {
			return err
		}
		data, err := json.Marshal(edited)
		if err != nil {
			return fmt.Errorf("page: storing the draft of page %d: %w", base.ID, err)
		}
		if err := tx.Save(&pageDraft{PageID: base.ID, Slug: base.Slug, Data: string(data)}).Error; err != nil {
			return err
		}
	} else if err := deleteDrafts(tx, base.ID); err != nil {
		return err
	}
	// UpdateColumn, because a draft does not change when the live page was last updated.
	return tx.Model(&BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("has_unpublished_changes", base.HasUnpublishedChanges).Error
}

func deleteDrafts(tx *gorm.DB, ids any) error {
	return tx.Where("page_id IN (?)", ids).Delete(&pageDraft{}).Error
}
