package page

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/logs"
	"gotail.org/internal/migrate"
	"gotail.org/internal/unique"
)

// extrasModel is the table of one page type's own fields: BaseID (the page ID), then the
// fields of the type, whose places in it are in index.
type extrasModel struct {
	proto reflect.Type
	index [][]int
	table string // explicit GORM table name
}

var basePageType = reflect.TypeFor[BasePage]()

// ownFields lists the fields of a page type apart from BasePage, which may be deeper inside.
func ownFields(t reflect.Type) []reflect.StructField {
	var out []reflect.StructField
	add := func(f reflect.StructField) {
		same := func(o reflect.StructField) bool { return o.Name == f.Name }
		if i := slices.IndexFunc(out, same); i < 0 {
			out = append(out, f)
		} else if len(f.Index) < len(out[i].Index) {
			out[i] = f
		}
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Type == basePageType {
			continue
		}
		if f.Anonymous && embedsBasePage(f.Type) {
			for _, inner := range ownFields(f.Type) {
				inner.Index = append([]int{i}, inner.Index...)
				add(inner)
			}
		} else if f.IsExported() {
			add(f)
		}
	}
	return out
}

func embedsBasePage(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	f, ok := t.FieldByName("BasePage")
	return ok && f.Type == basePageType
}

// deriveExtras builds the storage model for a page type's own fields, or nil without any.
func deriveExtras(proto PageInterface) *extrasModel {
	own := ownFields(reflect.TypeOf(proto).Elem())
	if len(own) == 0 {
		return nil
	}
	m := &extrasModel{table: extrasTable(proto.ContentType())}
	fields := []reflect.StructField{{Name: "BaseID", Type: reflect.TypeFor[uint](), Tag: `gorm:"primaryKey"`}}
	for _, f := range own {
		tag := f.Tag
		if f.Anonymous { // reflect cannot embed a struct with methods, but GORM can be told
			tag = reflect.StructTag("gorm:" + strconv.Quote(strings.Trim(f.Tag.Get("gorm")+";embedded", ";")) + " " + string(tag))
		}
		fields = append(fields, reflect.StructField{Name: f.Name, Type: f.Type, Tag: tag})
		m.index = append(m.index, f.Index)
	}
	m.proto = reflect.StructOf(fields)
	return m
}

// sharedColumn returns the field of m that has a column of BasePage, or "".
func (m *extrasModel) sharedColumn() string {
	var schemas [2]*schema.Schema
	for i, t := range []reflect.Type{basePageType, m.proto} {
		var err error
		if schemas[i], err = schema.Parse(reflect.New(t).Interface(), &sync.Map{}, schema.NamingStrategy{}); err != nil {
			return "" // the migration reports it
		}
	}
	for _, f := range schemas[1].Fields {
		if f.DBName != "" && schemas[0].FieldsByDBName[f.DBName] != nil {
			return f.Name
		}
	}
	return ""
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

func (m *extrasModel) newRow(p PageInterface) any {
	row, v := reflect.New(m.proto), reflect.ValueOf(p).Elem()
	row.Elem().Field(0).SetUint(uint64(p.GetBasePage().ID))
	for i, index := range m.index {
		row.Elem().Field(i + 1).Set(v.FieldByIndex(index))
	}
	return row.Interface()
}

func (m *extrasModel) copyTo(p PageInterface, row any) {
	v := reflect.ValueOf(p).Elem()
	for i, index := range m.index {
		v.FieldByIndex(index).Set(reflect.ValueOf(row).Elem().Field(i + 1))
	}
}

func checkUnique(ctx context.Context, tx *gorm.DB, p PageInterface) error {
	m, ok := lookupExtras(p.ContentType())
	if !ok {
		return nil
	}
	return unique.Check(tx.WithContext(ctx).Table(m.table), m.newRow(p), "page")
}

func saveExtras(ctx context.Context, tx *gorm.DB, p PageInterface) error {
	m, ok := lookupExtras(p.ContentType())
	if !ok {
		return nil
	}
	if err := checkUnique(ctx, tx, p); err != nil {
		return err
	}
	row := m.newRow(p)
	if err := tx.WithContext(ctx).Table(m.table).Omit(clause.Associations).Save(row).Error; err != nil {
		return fmt.Errorf("page: saving extras for %s: %w", p.ContentType(), err)
	}
	m.copyTo(p, row) // with the defaults of the columns
	return nil
}

// loadExtras fills the own fields of pages of one type. Without a stored row they keep
// their zero values.
func loadExtras(ctx context.Context, db *gorm.DB, contentType string, pages []PageInterface) error {
	m, ok := lookupExtras(contentType)
	if !ok {
		return nil
	}
	for some := range slices.Chunk(pages, 500) {
		byID := make(map[uint]PageInterface, len(some))
		for _, p := range some {
			byID[p.GetBasePage().ID] = p
		}
		rows := reflect.New(reflect.SliceOf(m.proto))
		err := db.WithContext(ctx).Table(m.table).Where("base_id IN ?", slices.Collect(maps.Keys(byID))).Find(rows.Interface()).Error
		if err != nil {
			return fmt.Errorf("page: loading extras for %s: %w", contentType, err)
		}
		for i := range rows.Elem().Len() {
			row := rows.Elem().Index(i)
			m.copyTo(byID[uint(row.Field(0).Uint())], row.Addr().Interface())
		}
	}
	return nil
}

// Migrate creates or updates the tables of pages and sites. MigrateExtras has to follow.
func Migrate(db *gorm.DB) error {
	table := db.Migrator()
	hasMarked := table.HasTable(&BasePage{}) && table.HasColumn(&BasePage{}, marked)
	err := migrateUnderViews(db, func(db *gorm.DB) error {
		if hasMarked {
			if err := removeMarked(db); err != nil {
				return err
			}
		}
		return migrate.Tables(db, &BasePage{}, &Site{})
	})
	if err != nil || !hasMarked {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		return migrateUnderViews(tx, func(db *gorm.DB) error { return db.Exec("ALTER TABLE gotail_pages DROP COLUMN " + marked).Error })
	})
	if err != nil { // a view of the project asks for it, and an empty column does no harm
		logs.Default().Warn("gotail page: nothing sets gotail_pages."+marked+" any more, but it cannot be dropped", "error", err)
	}
	return nil
}

// marked is a column from before there was a trash, when a deleted page was only marked.
const marked = "deleted_at"

func removeMarked(db *gorm.DB) error {
	if err := db.Where(marked + " IS NOT NULL").Delete(&BasePage{}).Error; err != nil {
		return fmt.Errorf("page: removing the pages with a %s, to which your own tables must not refer any more: %w", marked, err)
	}
	indexes, err := db.Migrator().GetIndexes(&BasePage{})
	if err != nil {
		return err
	}
	for _, index := range indexes { // SQLite keeps a column that one of them needs
		if name := index.Name(); name == "idx_gotail_pages_live_path" || slices.Contains(index.Columns(), marked) {
			if err := db.Migrator().DropIndex(&BasePage{}, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// MigrateExtras migrates the tables of the registered page types, drafts, previews, reviews
// and schedules, and their views. On PostgreSQL that is one step for the servers that are running already.
func MigrateExtras(db *gorm.DB) error {
	tables := func(db *gorm.DB) error {
		if err := migrate.Tables(db, &pageDraft{}, &preview{}, &Review{}, &Schedule{}); err != nil {
			return fmt.Errorf("page: migrating drafts, previews, reviews and schedules: %w", err)
		}
		slug := "data ->> 'Slug'"
		if db.Dialector.Name() == "postgres" {
			slug = "data::json ->> 'Slug'"
		}
		// Once the slug of a draft was only in its data, where checkPathFree does not look.
		if err := db.Model(&pageDraft{}).Where("slug IS NULL").UpdateColumn("slug", gorm.Expr(slug)).Error; err != nil {
			return fmt.Errorf("page: reading the slugs of the drafts: %w", err)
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
