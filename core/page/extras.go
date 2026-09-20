package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
)

// extrasModel describes the derived 1:1 storage table for one content type.
// The proto is a runtime-built struct: BaseID (PK, = pages.id) plus each
// exported non-embedded field of the page struct, with its original tags.
type extrasModel struct {
	proto reflect.Type
	table string // explicit GORM table name
}

// deriveExtras builds the storage model for a page type's extra fields, or
// nil when the type declares none. The page type declares its fields once and
// the framework creates the 1:1 side table with real columns from them
// (multi-table inheritance).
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

	ct := proto.ContentType()
	last := ct
	if i := strings.LastIndex(ct, "."); i >= 0 {
		last = ct[i+1:]
	}
	var sb []byte
	for i, r := range last {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb = append(sb, '_')
			}
			sb = append(sb, byte(r-'A'+'a'))
		} else {
			sb = append(sb, byte(r))
		}
	}
	table := string(sb)
	if !strings.HasSuffix(table, "s") {
		table += "s"
	}

	return &extrasModel{proto: reflect.StructOf(fields), table: table}
}

// lookupExtras returns the storage model for a content type.
func lookupExtras(contentType string) (*extrasModel, bool) {
	typeMu.RLock()
	defer typeMu.RUnlock()
	e := pageTypes[contentType].extras
	if e == nil {
		return nil, false
	}
	return e, true
}

// AllExtrasModels returns a fresh instance of every registered extras model,
// keyed by content type (for AutoMigrate).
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

// populateExtrasRow builds a fresh extras row value for p with BaseID set and
// the page's extra fields copied in.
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

// saveExtras upserts the extras row for p within tx. Page types without extra
// fields are a no-op.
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

// loadExtras fills p's extra fields from the storage table. A missing row
// leaves the fields at their zero values.
func loadExtras(ctx context.Context, db *gorm.DB, base *BasePage, p PageInterface) error {
	m, ok := lookupExtras(base.ContentType)
	if !ok {
		return nil
	}
	row := reflect.New(m.proto).Interface()
	err := db.WithContext(ctx).Table(m.table).Where("base_id = ?", base.ID).First(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("page: loading extras for %s: %w", base.ContentType, err)
	}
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
	return nil
}

// deleteExtras removes the extras rows for the given page IDs across all
// registered extras tables.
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

// extrasChanged reports whether p's extras row differs from the stored one.
func extrasChanged(ctx context.Context, tx *gorm.DB, base *BasePage, p PageInterface) (bool, error) {
	m, ok := lookupExtras(base.ContentType)
	if !ok {
		return false, nil
	}
	row, err := populateExtrasRow(m, p, base.ID)
	if err != nil {
		return false, err
	}

	existing := reflect.New(m.proto).Interface()
	err = tx.WithContext(ctx).Table(m.table).Where("base_id = ?", base.ID).First(existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// No stored row: changed iff the new row has non-zero fields.
		zero := reflect.New(m.proto).Interface()
		zv := reflect.ValueOf(zero).Elem()
		bf, _ := m.proto.FieldByName("BaseID")
		zv.FieldByIndex(bf.Index).SetUint(uint64(base.ID))
		return !reflect.DeepEqual(row, zero), nil
	}
	if err != nil {
		return false, fmt.Errorf("page: loading extras for %s: %w", base.ContentType, err)
	}
	return !reflect.DeepEqual(row, existing), nil
}

// MigrateExtras migrates the storage tables of all registered page types and
// (re)creates their read views. Both live here so that a caller preparing the
// page schema gets the plain-GORM read path from the same call.
func MigrateExtras(db *gorm.DB) error {
	for ct, model := range AllExtrasModels() {
		if err := db.Table(ExtrasTableName(ct)).AutoMigrate(model); err != nil {
			return fmt.Errorf("page: migrating extras for %s: %w", ct, err)
		}
	}
	return CreateViews(db)
}
