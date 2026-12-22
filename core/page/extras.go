package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/migrate"
)

// extrasModel is the table of one page type's own fields. proto is BaseID (the page ID)
// plus each exported, non-embedded field of the type.
type extrasModel struct {
	proto reflect.Type
	table string // explicit GORM table name
}

// deriveExtras builds the storage model for a page type's own fields, or nil without any.
func deriveExtras(proto PageInterface) *extrasModel {
	t := reflect.ValueOf(proto).Elem().Type()

	fields := []reflect.StructField{
		{Name: "BaseID", Type: reflect.TypeOf(uint(0)), Tag: `gorm:"primaryKey"`},
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		fields = append(fields, reflect.StructField{Name: f.Name, Type: f.Type, Tag: f.Tag})
	}
	if len(fields) == 1 {
		return nil
	}

	return &extrasModel{proto: reflect.StructOf(fields), table: extrasTable(proto.ContentType())}
}

// extrasTable names the table of a content type, "blog_article_page" for
// "blog.ArticlePage". The package keeps it apart from other types and GoTail's own tables.
func extrasTable(contentType string) string {
	parts := strings.Split(contentType, ".")
	for i, part := range parts {
		parts[i] = schema.NamingStrategy{}.ColumnName("", part)
	}
	return strings.Join(parts, "_")
}

func lookupExtras(contentType string) (*extrasModel, bool) {
	typeMu.RLock()
	defer typeMu.RUnlock()
	e := pageTypes[contentType].extras
	if e == nil {
		return nil, false
	}
	return e, true
}

// AllExtrasModels returns an empty row of every extras table, keyed by content type.
func AllExtrasModels() map[string]any {
	typeMu.RLock()
	defer typeMu.RUnlock()
	out := make(map[string]any, len(pageTypes))
	for ct, e := range pageTypes {
		if e.extras == nil {
			continue
		}
		out[ct] = reflect.New(e.extras.proto).Interface()
	}
	return out
}

// ExtrasTableName returns the storage table name for a content type.
func ExtrasTableName(contentType string) string {
	m, ok := lookupExtras(contentType)
	if !ok {
		return ""
	}
	return m.table
}

// populateExtrasRow copies p's own fields into a new extras row for baseID.
func populateExtrasRow(m *extrasModel, p PageInterface, baseID uint) (any, error) {
	row := reflect.New(m.proto).Interface()
	rv := reflect.ValueOf(row).Elem()
	bf, _ := m.proto.FieldByName("BaseID")
	rv.FieldByIndex(bf.Index).SetUint(uint64(baseID))

	v := reflect.ValueOf(p)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	for i := 0; i < v.Type().NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		j, ok := m.proto.FieldByName(f.Name)
		if !ok {
			return nil, fmt.Errorf("page: %s field %q missing from extras model", p.ContentType(), f.Name)
		}
		rv.FieldByIndex(j.Index).Set(v.Field(i))
	}
	return row, nil
}

func saveExtras(ctx context.Context, tx *gorm.DB, p PageInterface) error {
	base := p.GetBasePage()
	m, ok := lookupExtras(p.ContentType())
	if !ok {
		return nil
	}
	row, err := populateExtrasRow(m, p, base.ID)
	if err != nil {
		return err
	}
	if err := tx.WithContext(ctx).Table(m.table).Save(row).Error; err != nil {
		return fmt.Errorf("page: saving extras for %s: %w", p.ContentType(), err)
	}
	return nil
}

// loadExtras fills p's own fields. Without a stored row they keep their zero values.
func loadExtras(ctx context.Context, db *gorm.DB, base *BasePage, p PageInterface) error {
	m, ok := lookupExtras(base.ContentType)
	if !ok {
		return nil
	}
	row := reflect.New(m.proto).Interface()
	err := lookup.First(db.WithContext(ctx).Table(m.table).Where("base_id = ?", base.ID), row)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("page: loading extras for %s: %w", base.ContentType, err)
	}
	copyExtras(row, p)
	return nil
}

func copyExtras(row any, p PageInterface) {
	rv := reflect.ValueOf(row).Elem()
	v := reflect.ValueOf(p)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	for i := 0; i < rv.Type().NumField(); i++ {
		f := rv.Type().Field(i)
		if !f.IsExported() || f.Anonymous || f.Name == "BaseID" {
			continue
		}
		j, ok := v.Type().FieldByName(f.Name)
		if !ok {
			continue
		}
		v.FieldByIndex(j.Index).Set(rv.Field(i))
	}
}

// deleteExtras removes the extras rows of the given pages from every table.
func deleteExtras(ctx context.Context, tx *gorm.DB, ids []uint) error {
	typeMu.RLock()
	tables := make([]string, 0, len(pageTypes))
	for _, e := range pageTypes {
		if e.extras != nil {
			tables = append(tables, e.extras.table)
		}
	}
	typeMu.RUnlock()
	for _, table := range tables {
		if err := tx.WithContext(ctx).Table(table).Where("base_id IN ?", ids).Delete(nil).Error; err != nil {
			return fmt.Errorf("page: deleting extras from %s: %w", table, err)
		}
	}
	return nil
}

// Migrate creates or updates the tables of pages and sites. MigrateExtras has to follow.
func Migrate(db *gorm.DB) error {
	return migrateUnderViews(db, func(db *gorm.DB) error {
		return migrate.Tables(db, &BasePage{}, &Site{})
	})
}

// MigrateExtras migrates the tables of the registered page types and of their drafts, and
// their views. On PostgreSQL that is one step for the servers that are running already.
func MigrateExtras(db *gorm.DB) error {
	tables := func(db *gorm.DB) error {
		if err := db.AutoMigrate(&pageDraft{}); err != nil {
			return fmt.Errorf("page: migrating drafts: %w", err)
		}
		for ct, model := range AllExtrasModels() {
			if err := migrate.Tables(db.Table(ExtrasTableName(ct)), model); err != nil {
				return fmt.Errorf("page: migrating extras for %s: %w", ct, err)
			}
		}
		return nil
	}
	all := func(db *gorm.DB) error {
		if err := migrateUnderViews(db, tables); err != nil {
			return err
		}
		return CreateViews(db)
	}
	if db.Dialector.Name() == "postgres" {
		return db.Transaction(all)
	}
	return all(db)
}
