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

	"gotail.org/internal/changes"
	"gotail.org/internal/migrate"
	"gotail.org/internal/unique"
)

// extrasModel is the table of one page type's own fields: BaseID (the page ID), then the
// fields of the type, whose places in it are in index.
type extrasModel struct {
	proto reflect.Type
	index [][]int
	table string // explicit GORM table name
	// notNull are the pointers whose column allows no null. A draft may be unfinished, so an empty one is stored as "" or 0 there.
	notNull []*schema.Field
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
	fields := []reflect.StructField{{Name: "BaseID", Type: reflect.TypeFor[ownerID](), Tag: `gorm:"primaryKey"`}}
	whole := (&extrasModel{proto: reflect.TypeOf(proto).Elem()}).schema()
	for _, f := range own {
		if whole != nil && whole.Relationships.Relations[f.Name] != nil && whole.Relationships.Relations[f.Name].Type != schema.BelongsTo {
			continue // its rows are in a table of their own, and have the key of the page
		}
		tag := f.Tag
		if f.Anonymous { // reflect cannot embed a struct with methods, but GORM can be told
			tag = reflect.StructTag("gorm:" + strconv.Quote(strings.Trim(f.Tag.Get("gorm")+";embedded", ";")) + " " + string(tag))
		}
		fields = append(fields, reflect.StructField{Name: f.Name, Type: f.Type, Tag: tag})
		m.index = append(m.index, f.Index)
	}
	if len(m.index) == 0 {
		return nil
	}
	m.proto = reflect.StructOf(fields)
	if s := m.schema(); s != nil {
		for _, f := range s.Fields {
			if f.DBName != "" && f.NotNull && f.FieldType.Kind() == reflect.Pointer {
				m.notNull = append(m.notNull, f)
			}
		}
	}
	return m
}

// schema is nil when GORM cannot read the type. The migration reports that.
func (m *extrasModel) schema() *schema.Schema {
	s, err := schema.Parse(reflect.New(m.proto).Interface(), &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		return nil
	}
	return s
}

// sharedColumn returns the field of m that has a column of BasePage, or "".
func (m *extrasModel) sharedColumn() string {
	base, own := (&extrasModel{proto: basePageType}).schema(), m.schema()
	if base == nil || own == nil {
		return ""
	}
	for _, f := range own.Fields {
		if f.DBName != "" && base.FieldsByDBName[f.DBName] != nil {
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

// newRow is what the database gets for p. A new page has the defaults of the columns where it has nothing itself.
func (m *extrasModel) newRow(p PageInterface, isNew bool) any {
	row, v := reflect.New(m.proto), reflect.ValueOf(p).Elem()
	row.Elem().Field(0).SetUint(uint64(p.GetBasePage().ID))
	for i, index := range m.index {
		row.Elem().Field(i + 1).Set(v.FieldByIndex(index))
	}
	for _, f := range m.notNull {
		if field := f.ReflectValueOf(context.Background(), row.Elem()); field.IsNil() && !(isNew && f.HasDefaultValue) {
			field.Set(reflect.New(f.FieldType.Elem()))
		}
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
	return unique.Check(tx.WithContext(ctx).Table(m.table), m.newRow(p, false), "page", func(id uint) string {
		var trashed BasePage // without a title when it is not there
		_ = tx.WithContext(ctx).Unscoped().Where("id = ? AND deleted_at IS NOT NULL", id).Limit(1).Find(&trashed)
		return trashed.Title
	})
}

func saveExtras(ctx context.Context, tx *gorm.DB, p PageInterface, isNew bool) error {
	m, ok := lookupExtras(p.ContentType())
	if !ok {
		return nil
	}
	if err := checkUnique(ctx, tx, p); err != nil {
		return err
	}
	row := m.newRow(p, isNew)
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
	return migrateUnderViews(db, func(db *gorm.DB) error {
		if err := migrate.Tables(db, &BasePage{}, &Site{}, &changes.Count{}); err != nil {
			return err
		}
		return changes.Start(db)
	})
}

// MigrateExtras migrates the tables of the registered page types, drafts, previews, reviews
// and schedules, and their views, in one step for the servers that are running already.
func MigrateExtras(db *gorm.DB) error {
	tables := func(db *gorm.DB) error {
		if err := migrate.Tables(db, &pageDraft{}, &preview{}, &Review{}, &Schedule{}); err != nil {
			return fmt.Errorf("page: migrating drafts, previews, reviews and schedules: %w", err)
		}
		for _, proto := range prototypes() { // a list of rows says with a tag what becomes of them, and GORM has to know that before it makes their table
			_ = (&gorm.Statement{DB: db}).Parse(proto)
		}
		for ct, model := range AllExtrasModels() {
			changed := func(tx *gorm.DB, c migrate.Changes) error { return changeStored(tx, ct, c) }
			if err := migrate.Model(db.Table(ExtrasTableName(ct)), model, changed); err != nil {
				return fmt.Errorf("page: migrating extras for %s: %w", ct, err)
			}
		}
		return nil
	}
	return migrate.AllOrNothing(db, func(db *gorm.DB) error {
		if err := migrateUnderViews(db, tables); err != nil {
			return err
		}
		return CreateViews(db)
	})
}
