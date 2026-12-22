package page

import (
	"fmt"
	"reflect"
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
	for view, query := range existing {
		want, ok := wanted[view]
		if ok && (want == query || replaceView(db, view, want)) {
			delete(wanted, view)
		} else if err := dropView(db, view); err != nil {
			return err
		}
	}
	for view, query := range wanted {
		if err := createView(db, "CREATE VIEW", view, query); err != nil {
			return fmt.Errorf("page: creating the view %s: %w", view, err)
		}
	}
	return nil
}

func createView(db *gorm.DB, create, view, query string) error {
	name := db.Statement.Quote(view)
	if db.Dialector.Name() != "postgres" {
		return db.Exec(create + " " + name + " AS " + query).Error
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(create + " " + name + " AS " + query).Error; err != nil {
			return err
		}
		// PostgreSQL gives the query of a view back in its own words, so this keeps ours.
		return tx.Exec("COMMENT ON VIEW " + name + " IS " + literal(query)).Error
	})
}

// replaceView changes a view that a project's own views may use, if PostgreSQL lets it.
func replaceView(db *gorm.DB, view, query string) bool {
	quiet := db.Session(&gorm.Session{Logger: logger.Discard})
	return db.Dialector.Name() == "postgres" && createView(quiet, "CREATE OR REPLACE VIEW", view, query) == nil
}

func literal(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

// managedViews returns the queries of the views with viewJoin in them, also of gone types.
func managedViews(db *gorm.DB) (map[string]string, error) {
	query := "SELECT name, sql AS query FROM sqlite_master WHERE type = 'view' AND sql LIKE ?"
	if db.Dialector.Name() == "postgres" {
		query = `SELECT viewname AS name, coalesce(obj_description(format('%I.%I', schemaname, viewname)::regclass), '') AS query
			FROM pg_views WHERE schemaname = current_schema() AND definition LIKE ?`
	}
	var rows []struct{ Name, Query string }
	if err := db.Raw(query, "%"+viewJoin+"%").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("page: listing views: %w", err)
	}
	views := make(map[string]string, len(rows))
	for _, row := range rows {
		if !strings.HasPrefix(row.Name, viewPrefix) {
			continue // the project's own, which joins the tables as ours do
		}
		_, own, _ := strings.Cut(row.Query, " AS ")
		if db.Dialector.Name() == "postgres" {
			own = row.Query
		}
		views[row.Name] = own
	}
	return views, nil
}

func dropView(db *gorm.DB, view string) error {
	if err := db.Exec("DROP VIEW IF EXISTS " + db.Statement.Quote(view)).Error; err != nil {
		return fmt.Errorf("page: dropping the view %s, which a view of your own may use: %w", view, err)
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
	for view := range views {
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
	return "SELECT " + strings.Join(columns, ", ") + " FROM pages p LEFT JOIN " + db.Statement.Quote(own.table) + " x ON " + viewJoin +
		" WHERE p.content_type = " + literal(contentType) + " AND p.deleted_at IS NULL", nil
}

func columnsOf(db *gorm.DB, model any) ([]string, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return nil, fmt.Errorf("page: reading the columns of %T: %w", model, err)
	}
	return stmt.Schema.DBNames, nil
}
