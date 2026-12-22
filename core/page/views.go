package page

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	viewPrefix = "page_"
	viewJoin   = "x.base_id = p.id"
)

// ViewName returns the read view of contentType, e.g. "page_blog_article_page", or "" when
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

// CreateViews keeps one read-only view per page type with extra fields. The view joins
// "pages" with the type's own table, so plain GORM can read both as one.
func CreateViews(db *gorm.DB) error {
	existing, err := managedViews(db)
	if err != nil {
		return err
	}
	wanted := map[string]string{}
	for contentType, view := range AllViewNames() {
		if wanted[view], err = viewQuery(db, contentType); err != nil {
			return err
		}
	}
	for _, view := range existing {
		if query, ok := wanted[view]; ok && sameColumns(db, view, query) {
			delete(wanted, view)
		} else if err := dropView(db, view); err != nil {
			return err
		}
	}
	for view, query := range wanted {
		if err := db.Exec("CREATE VIEW " + db.Statement.Quote(view) + " AS " + query).Error; err != nil {
			return fmt.Errorf("page: creating the view %s: %w", view, err)
		}
	}
	return nil
}

// managedViews lists the views with viewJoin in them, also those of types that are gone.
func managedViews(db *gorm.DB) ([]string, error) {
	query := "SELECT name FROM sqlite_master WHERE type = 'view' AND sql LIKE ?"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT viewname FROM pg_views WHERE schemaname = current_schema() AND definition LIKE ?"
	}
	var names []string
	if err := db.Raw(query, "%"+viewJoin+"%").Scan(&names).Error; err != nil {
		return nil, fmt.Errorf("page: listing views: %w", err)
	}
	return names, nil
}

func dropView(db *gorm.DB, view string) error {
	if err := db.Exec("DROP VIEW IF EXISTS " + db.Statement.Quote(view)).Error; err != nil {
		return fmt.Errorf("page: dropping the view %s: %w", view, err)
	}
	return nil
}

// migrateUnderViews runs migrate, which changes tables that views show. No database changes
// the type of such a column, so when migrate fails it runs again without the views.
func migrateUnderViews(db *gorm.DB, migrate func(db *gorm.DB) error) error {
	if db.Session(&gorm.Session{Logger: logger.Discard}).Transaction(migrate) == nil {
		return nil
	}
	views, err := managedViews(db)
	if err != nil {
		return err
	}
	for _, view := range views {
		if err := dropView(db, view); err != nil {
			return err
		}
	}
	return migrate(db)
}

func viewQuery(db *gorm.DB, contentType string) (string, error) {
	own, ok := lookupExtras(contentType)
	if !ok {
		return "", fmt.Errorf("page: %s has no extras table", contentType)
	}
	shared, err := columnsOf(db, &BasePage{})
	if err != nil {
		return "", err
	}
	extra, err := columnsOf(db, reflect.New(own.proto).Interface())
	if err != nil {
		return "", err
	}
	var columns []string
	for _, c := range shared {
		columns = append(columns, "p."+db.Statement.Quote(c))
	}
	for _, c := range extra {
		if c != "base_id" { // the view has it as id
			columns = append(columns, "x."+db.Statement.Quote(c))
		}
	}
	return "SELECT " + strings.Join(columns, ", ") + " FROM pages p JOIN " + db.Statement.Quote(own.table) + " x ON " + viewJoin, nil
}

func columnsOf(db *gorm.DB, model any) ([]string, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return nil, fmt.Errorf("page: reading the columns of %T: %w", model, err)
	}
	return stmt.Schema.DBNames, nil
}

func sameColumns(db *gorm.DB, view, query string) bool {
	db = db.Session(&gorm.Session{Logger: logger.Discard})
	var columns [2][]string
	for i, from := range []string{db.Statement.Quote(view), "(" + query + ") q"} {
		rows, err := db.Raw("SELECT * FROM " + from + " LIMIT 0").Rows()
		if err != nil {
			return false
		}
		columns[i], err = rows.Columns()
		_ = rows.Close()
		if err != nil {
			return false
		}
	}
	return slices.Equal(columns[0], columns[1])
}
