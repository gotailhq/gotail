package page

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// viewPrefix marks generated views. CreateViews drops every view that starts with it.
const viewPrefix = "page_"

// ViewName returns the read view of contentType, e.g. "page_article_pages", or "" when
// the type has no extra fields.
func ViewName(contentType string) string {
	m, ok := lookupExtras(contentType)
	if !ok {
		return ""
	}
	return viewPrefix + m.table
}

// AllViewNames returns the views of all page types that have one, keyed by content type.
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

// CreateViews rebuilds one read-only view per page type with extra fields. The view joins
// "pages" with the type's own table, so plain GORM can read both as one.
func CreateViews(db *gorm.DB) error {
	ctx := context.Background()
	if err := dropManagedViews(ctx, db); err != nil {
		return err
	}
	for ct := range AllViewNames() {
		ddl, err := viewDDL(db, ct)
		if err != nil {
			return err
		}
		if err := db.WithContext(ctx).Exec(ddl).Error; err != nil {
			return fmt.Errorf("page: creating view for %s: %w", ct, err)
		}
	}
	return nil
}

// dropManagedViews drops every view named with viewPrefix, so no stale view survives.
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
		if err := db.WithContext(ctx).Exec("DROP VIEW IF EXISTS " + db.Statement.Quote(name)).Error; err != nil {
			return fmt.Errorf("page: dropping view %s: %w", name, err)
		}
	}
	return nil
}

func viewDDL(db *gorm.DB, contentType string) (string, error) {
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
		selects = append(selects, "p."+db.Statement.Quote(c))
	}
	for _, c := range extras {
		selects = append(selects, "x."+db.Statement.Quote(c))
	}

	return fmt.Sprintf(
		"CREATE VIEW %s AS SELECT %s FROM pages p JOIN %s x ON x.base_id = p.id",
		db.Statement.Quote(view), strings.Join(selects, ", "), db.Statement.Quote(table),
	), nil
}

func basePageColumns() ([]string, error) {
	return structColumns(reflect.TypeOf(BasePage{}))
}

// extrasColumns leaves out base_id, which the view already has as id.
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

// structColumns returns the GORM column names of t, including embedded structs.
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

// columnName returns a field's column: its `column:` tag, else GORM's default name.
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
