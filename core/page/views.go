package page

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Reading a page with plain GORM needs one table that holds both the shared
// page columns and the page type's own columns, because GORM maps one struct
// to one table and cannot pick a Go type per row. Storage stays split — the
// tree operations need a single `pages` table for every page, whatever its
// type — so the read path gets a view that joins the two:
//
//	article_page_view  =  pages  JOIN  article_pages
//
// With it, fetching a page type is what a GORM user expects:
//
//	var articles []models.ArticlePage
//	db.Table("article_page_view").Where("live = ?", true).Find(&articles)
//
// No MaterializePage, no GetBasePage, no registry lookup at read time: the
// columns are the struct's fields, so filtering and sorting work on real
// columns under their own names (WHERE rating > 5, ORDER BY scheduled_at).
//
// Views are derived data: they are regenerated from the registered page types
// on every start, so adding a field to a page type needs no migration for the
// read path. They own no data, and nothing is duplicated between the two
// tables.

// viewPrefix names the views this package generates. It is a prefix rather
// than a suffix so that a view an application creates for itself (commonly
// `<something>_view`) is never mistaken for one of ours: only views starting
// with page_ are dropped and rebuilt.
const viewPrefix = "page_"

// ViewName returns the view that serves contentType as one flat table, or ""
// when the type has no extra fields (such a page is fully described by the
// `pages` row, so `pages` itself is queryable).
//
// The name is derived from the type's storage table:
//
//	models.ArticlePage -> article_pages -> page_article_pages
//	section.SectionPage -> section_pages -> page_section_pages
func ViewName(contentType string) string {
	m, ok := lookupExtras(contentType)
	if !ok {
		return ""
	}
	return viewPrefix + m.table
}

// AllViewNames returns the view of every registered page type, keyed by
// content type (types without extra fields are omitted).
func AllViewNames() map[string]string {
	typeMu.RLock()
	defer typeMu.RUnlock()
	out := make(map[string]string, len(pageTypes))
	for ct, e := range pageTypes {
		if e.extras != nil {
			out[ct] = viewPrefix + e.extras.table
		}
	}
	return out
}

// CreateViews (re)creates one view per registered page type that has extra
// fields, so a page type can be read as a single table. It is safe to call on
// every start: views are dropped and rebuilt, so a field added to a page type
// appears without a data migration.
//
// The views are read-only. Writes continue to go through Store, which keeps
// the `pages` row and the extras row in the same transaction.
func CreateViews(db *gorm.DB) error {
	ctx := context.Background()
	if err := dropManagedViews(ctx, db); err != nil {
		return err
	}
	for ct := range AllViewNames() {
		ddl, err := viewDDL(ct)
		if err != nil {
			return err
		}
		if err := db.WithContext(ctx).Exec(ddl).Error; err != nil {
			return fmt.Errorf("page: creating view for %s: %w", ct, err)
		}
	}
	return nil
}

// dropManagedViews removes the views this package created, so a stale one (a
// renamed page type, a removed field) cannot survive a restart. Only views
// named like ours are touched.
func dropManagedViews(ctx context.Context, db *gorm.DB) error {
	var names []string
	switch db.Dialector.Name() {
	case "postgres":
		if err := db.WithContext(ctx).
			Raw("SELECT viewname FROM pg_views WHERE schemaname = current_schema()").
			Scan(&names).Error; err != nil {
			return fmt.Errorf("page: listing views: %w", err)
		}
	default: // sqlite
		if err := db.WithContext(ctx).
			Raw("SELECT name FROM sqlite_master WHERE type = 'view'").
			Scan(&names).Error; err != nil {
			return fmt.Errorf("page: listing views: %w", err)
		}
	}
	for _, name := range names {
		if !strings.HasPrefix(name, viewPrefix) {
			continue
		}
		if err := db.WithContext(ctx).Exec("DROP VIEW IF EXISTS " + name).Error; err != nil {
			return fmt.Errorf("page: dropping view %s: %w", name, err)
		}
	}
	return nil
}

// viewDDL builds the CREATE VIEW statement for one page type: every column of
// the `pages` row followed by every column of the type's extras row.
func viewDDL(contentType string) (string, error) {
	table := ExtrasTableName(contentType)
	view := ViewName(contentType)
	if table == "" || view == "" {
		return "", fmt.Errorf("page: %s has no extras table", contentType)
	}

	cols, err := basePageColumns()
	if err != nil {
		return "", err
	}
	extras, err := extrasColumns(contentType)
	if err != nil {
		return "", err
	}

	selects := make([]string, 0, len(cols)+len(extras))
	for _, c := range cols {
		selects = append(selects, "p."+c)
	}
	selects = append(selects, extras...)

	return fmt.Sprintf(
		"CREATE VIEW %s AS SELECT %s FROM pages p JOIN %s x ON x.base_id = p.id",
		view, strings.Join(selects, ", "), table,
	), nil
}

// basePageColumns returns the column names of BasePage, including the embedded
// SEO fields, in declaration order.
func basePageColumns() ([]string, error) {
	return structColumns(reflect.TypeOf(BasePage{}))
}

// extrasColumns returns the extras table's columns except its base_id foreign
// key, which the join already provides as `id`.
func extrasColumns(contentType string) ([]string, error) {
	m, ok := lookupExtras(contentType)
	if !ok {
		return nil, fmt.Errorf("page: %s has no extras table", contentType)
	}
	cols, err := structColumns(m.proto)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		if c == "base_id" {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// structColumns maps a struct type to its GORM column names, flattening
// embedded structs (SEOFields) like GORM does.
func structColumns(t reflect.Type) ([]string, error) {
	naming := schema.NamingStrategy{}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Anonymous {
			inner, err := structColumns(f.Type)
			if err != nil {
				return nil, err
			}
			out = append(out, inner...)
			continue
		}
		out = append(out, columnName(naming, f))
	}
	return out, nil
}

// columnName resolves a field's column: an explicit `column:` tag wins,
// otherwise GORM's naming strategy applies (Subtitle -> subtitle).
func columnName(naming schema.NamingStrategy, f reflect.StructField) string {
	for _, part := range strings.Split(f.Tag.Get("gorm"), ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "column:") {
			if name := strings.TrimSpace(strings.TrimPrefix(part, "column:")); name != "" {
				return name
			}
		}
	}
	return naming.ColumnName("", f.Name)
}
