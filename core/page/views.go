package page

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"gotail.org/core/streamfield"
	"gotail.org/internal/instead"
	"gotail.org/internal/logs"
	"gotail.org/internal/plain"
	"gotail.org/internal/together"
)

const (
	viewPrefix = "page_"
	viewJoin   = "x.base_id = p.id"
)

// ViewName is the view of a type with fields of its own, such as "page_blog_article_page".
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

// CreateViews keeps a read-only view per type, which joins the pages with the type's own table.
func CreateViews(db *gorm.DB) error {
	existing, err := managedViews(db)
	if err != nil {
		return err
	}
	wanted := map[string]string{}
	for contentType, view := range AllViewNames() {
		if wanted[view], err = viewQuery(db, contentType, giveRows(db, contentType) == nil); err != nil {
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

// typeReader is a GORM plugin that sends queries on a page type to its view.
type typeReader struct{}

// ReadTypes lets db read page types with all their fields: db.Find(&stories).
func ReadTypes(db *gorm.DB) error {
	if db.Plugins[typeReader{}.Name()] != nil {
		return nil
	}
	return db.Use(typeReader{})
}

func (typeReader) Name() string { return "gotail:page_types" }

func (r typeReader) Initialize(db *gorm.DB) error {
	return errors.Join(
		db.Callback().Query().Before("gorm:query").Register(r.Name(), r.read),
		db.Callback().Query().Before("gorm:preload").Register(r.Name()+":blocks", r.bind),
		db.Callback().Query().After("gorm:query").Register(r.Name()+":again", func(db *gorm.DB) { giveBack(db.Statement) }),
		db.Callback().Row().After("gorm:row").Register(r.Name()+":again", func(db *gorm.DB) { giveBack(db.Statement) }),
		db.Callback().Row().Before("gorm:row").Register(r.Name(), r.read),
		db.Callback().Row().Before("gorm:row").Register(r.Name()+":preview", func(db *gorm.DB) {
			if _, isPreview := db.Get(keptContent); isPreview {
				_ = db.AddError(errNoPageType) // rows are read without bind
			}
		}),
		db.Callback().Create().Before("gorm:create").Register(r.Name(), r.create),
		db.Callback().Create().After("*").Register(r.Name()+":changed", r.changed),
		db.Callback().Update().After("*").Register(r.Name()+":changed", r.changed),
		db.Callback().Delete().After("*").Register(r.Name()+":changed", r.changed),
	)
}

// changed is for the tables with the own fields of the types, which are a part of their pages.
func (typeReader) changed(db *gorm.DB) {
	typeMu.RLock()
	defer typeMu.RUnlock()
	for _, e := range pageTypes {
		if e.extras != nil && e.extras.table == db.Statement.Table {
			together.Changed(db, BasePage{}.TableName())
		}
	}
}

func pageTypeOf(s *schema.Schema) (contentType string, ok bool) {
	if s == nil || s.Table != (BasePage{}).TableName() {
		return "", false
	}
	p, ok := reflect.New(s.ModelType).Interface().(PageInterface)
	if ok {
		contentType = p.ContentType()
	}
	return contentType, ok
}

func (typeReader) read(db *gorm.DB) {
	stmt := db.Statement
	for _, join := range stmt.Joins {
		s := stmt.Schema
		for name := range strings.SplitSeq(join.Name, ".") {
			if s == nil || s.Relationships.Relations[name] == nil {
				break
			}
			s = s.Relationships.Relations[name].FieldSchema
			if contentType, _ := pageTypeOf(s); ViewName(contentType) != "" && len(join.Selects) == 0 {
				db.AddError(fmt.Errorf("page: Joins(%[1]q) does not read the own fields of a %[2]s: use Preload(%[1]q)", join.Name, contentType))
			}
		}
	}
	contentType, ok := pageTypeOf(stmt.Schema)
	if !ok || stmt.TableExpr != nil || stmt.Table != stmt.Schema.Table {
		return
	}
	if from := source(db, contentType); from != "" {
		stmt.TableExpr = &clause.Expr{SQL: from + " AS " + stmt.Table}
		stmt.Clauses[instead.NotDeleted] = clause.Clause{Name: viewPrefix} // or GORM looks for the same once more, and around sortIDsFirst
	}
	named := *db.Config
	named.QueryFields = true // PostgreSQL refuses a prepared SELECT * once a newer server has added a column
	db.Config = &named
	if isList(stmt) && db.Dialector.Name() == "sqlite" {
		sortIDsFirst(stmt)
	}
}

// source is where a query finds the pages of a type, or "" for a type that is not registered. Those in the trash bin are only there for
// Unscoped.
func source(db *gorm.DB, contentType string) string {
	own, hasOwn := lookupExtras(contentType)
	_, ok := LookupPageType(contentType)
	switch {
	case !ok:
		return ""
	case hasOwn && !db.Statement.Unscoped:
		return db.Statement.Quote(viewPrefix + own.table)
	case hasOwn:
		all, err := join(db, contentType, own.columns(db), false)
		_ = db.AddError(err)
		return "(" + all + ")"
	}
	all := "SELECT * FROM gotail_pages WHERE content_type = " + literal(contentType)
	if !db.Statement.Unscoped {
		all += " AND deleted_at IS NULL"
	}
	return "(" + all + ")"
}

// isList reports whether a query reads some of many pages, in an order.
func isList(stmt *gorm.Statement) bool {
	has := func(name string) bool { return stmt.Clauses[name].Expression != nil }
	return has("ORDER BY") && has("LIMIT") && !has("GROUP BY") && !has("FROM") && stmt.ReflectValue.Kind() == reflect.Slice &&
		len(stmt.Joins)+len(stmt.Selects) == 0 && !slices.ContainsFunc(stmt.Schema.QueryClauses, isForeign) && !stmt.Distinct
}

// isForeign reports whether a clause belongs to a field of the project.
func isForeign(c clause.Interface) bool {
	_, isPart := c.(part)
	_, isNote := c.(plain.Note)
	_, isDeletedAt := c.(gorm.SoftDeleteQueryClause)
	return !isPart && !isNote && !isDeletedAt
}

// sortIDsFirst lets a query find the ids of its pages, and only then read these. SQLite sorts whole rows with all their texts
// otherwise: for the ten newest stories it carries every story along.
func sortIDsFirst(stmt *gorm.Statement) {
	some := pick{}
	for _, name := range []string{"WHERE", "ORDER BY", "LIMIT"} {
		some[name] = stmt.Clauses[name]
	}
	delete(stmt.Clauses, "LIMIT")
	stmt.Clauses["WHERE"] = clause.Clause{Name: "WHERE", Expression: clause.Where{Exprs: []clause.Expression{some}}}
}

// pick is the condition of sortIDsFirst, made of the clauses that a query had before.
type pick map[string]clause.Clause

// giveBack undoes read, for code that goes on with the same query, such as q.Find(&stories) and then q.Count(&n) or q.Delete(&stories).
func giveBack(stmt *gorm.Statement) {
	if stmt.Clauses[instead.NotDeleted].Name == viewPrefix {
		delete(stmt.Clauses, instead.NotDeleted)
		stmt.TableExpr = nil
	}
	if where, _ := stmt.Clauses["WHERE"].Expression.(clause.Where); len(where.Exprs) == 1 {
		if some, ok := where.Exprs[0].(pick); ok {
			maps.Copy(stmt.Clauses, some)
		}
	}
}

func (some pick) Build(builder clause.Builder) {
	stmt := builder.(*gorm.Statement)
	id := clause.Column{Table: stmt.Table, Name: clause.PrimaryKey}
	stmt.WriteQuoted(id)
	_, _ = stmt.WriteString(" IN (SELECT ")
	stmt.WriteQuoted(id)
	_, _ = stmt.WriteString(" FROM ")
	stmt.TableExpr.Build(stmt)
	_ = stmt.WriteByte(' ')
	whole := stmt.Clauses
	stmt.Clauses = some
	stmt.Build("WHERE", "ORDER BY", "LIMIT")
	stmt.Clauses = whole
	_ = stmt.WriteByte(')')
}

// lent is the connection for a query of a program without gotail.New, which has no callback for giveBack. By then the SQL is complete.
type lent struct {
	gorm.ConnPool
	stmt *gorm.Statement
}

func (c *lent) giveBack() gorm.ConnPool {
	c.stmt.ConnPool = c.ConnPool
	giveBack(c.stmt)
	return c.ConnPool
}

func (c *lent) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return c.giveBack().QueryContext(ctx, query, args...)
}

func (c *lent) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return c.giveBack().QueryRowContext(ctx, query, args...)
}

// bind gives the blocks on the pages that were read what the context of the query knows, and
// a preview its content.
func (typeReader) bind(db *gorm.DB) {
	stmt := db.Statement
	if _, ok := pageTypeOf(stmt.Schema); !ok || db.Error != nil || db.RowsAffected == 0 {
		return
	}
	ctx := context.WithoutCancel(stmt.Context)
	var shown *preview
	if kept, ok := db.Get(keptContent); ok {
		shown, ctx = kept.(*preview), InPreview(ctx, nil)
	}
	var paths []Path
	for row := range instead.RowsOf(stmt) {
		if row.Kind() != reflect.Struct || !row.CanAddr() {
			continue
		}
		p, isPage := row.Addr().Interface().(PageInterface)
		if shown != nil && isPage {
			switch p.GetBasePage().ID {
			case shown.PageID: // and not another page, which Preload reads along with it
				_ = db.AddError(setContent(ctx, db.Session(&gorm.Session{NewDB: true}), p, shown.Data))
			case 0: // Select has left it out
				_ = db.AddError(errNoPageType)
			}
		}
		if shown != nil || stmt.Context != context.Background() {
			on := ctx
			if isPage {
				on = logs.About(ctx, "page", p.GetBasePage().ID)
			}
			streamfield.Bind(on, row.Addr().Interface())
		}
		if isPage && len(paths) < together.Most {
			paths = append(paths, p.GetBasePage().Path)
		}
	}
	together.Note(db, stmt.Schema.Table, paths)
}

// create stands in for the clause of Path that GORM leaves out for Create when a statement is Unscoped.
func (typeReader) create(db *gorm.DB) {
	if _, ok := pageTypeOf(db.Statement.Schema); ok && db.Statement.Unscoped {
		db.Statement.AddClause(creates)
	}
}

func allStored(stmt *gorm.Statement) bool {
	for row := range instead.RowsOf(stmt) {
		if _, isNew := stmt.Schema.PrioritizedPrimaryField.ValueOf(stmt.Context, row); isNew {
			return false
		}
	}
	return true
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

// migrateUnderViews runs migrate, and again without the views if they were in its way.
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

// giveRows completes the table of a type: pages that are older than its first field have no row there.
func giveRows(db *gorm.DB, contentType string) error {
	table := db.Statement.Quote(ExtrasTableName(contentType))
	return db.Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		return tx.Exec("INSERT INTO "+table+" (base_id) SELECT p.id FROM gotail_pages p "+
			"WHERE p.content_type = ? AND NOT EXISTS (SELECT 1 FROM "+table+" x WHERE x.base_id = p.id)", contentType).Error
	})
}

// viewQuery only needs a LEFT JOIN when pages without a row of their own are left. With it the database cannot use an
// index on a field of the type, and reads every page for the ten newest.
func viewQuery(db *gorm.DB, contentType string, isComplete bool) (string, error) {
	own, ok := lookupExtras(contentType)
	if !ok {
		return "", fmt.Errorf("page: %s has no extras table", contentType)
	}
	stored, err := storedColumns(db, own.table)
	if err != nil {
		return "", err
	}
	all, err := join(db, contentType, stored, isComplete)
	return all + " AND p.deleted_at IS NULL", err
}

// join is a query for all pages of a type, with these columns of its own table.
func join(db *gorm.DB, contentType string, own []string, isComplete bool) (string, error) {
	shared, err := columnsOf(db, &BasePage{})
	if err != nil {
		return "", err
	}
	join, id := "LEFT JOIN", "p.id"
	if isComplete {
		join, id = "JOIN", "x.base_id AS id" // so that ORDER BY date, id can follow the index, too
	}
	columns := []string{id}
	for _, c := range shared {
		if c != "id" {
			columns = append(columns, "p."+db.Statement.Quote(c))
		}
	}
	for _, c := range own {
		isC := func(other string) bool { return strings.EqualFold(c, other) }
		if c != "base_id" && !slices.ContainsFunc(shared, isC) { // the view has it as id
			columns = append(columns, "x."+db.Statement.Quote(c))
		}
	}
	return "SELECT " + strings.Join(columns, ", ") + " FROM " + (BasePage{}).TableName() + " p " + join + " " + db.Statement.Quote(ExtrasTableName(contentType)) + " x ON " + viewJoin +
		" WHERE p.content_type = " + literal(contentType), nil
}

func columnsOf(db *gorm.DB, model any) ([]string, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return nil, fmt.Errorf("page: reading the columns of %T: %w", model, err)
	}
	return stmt.Schema.DBNames, nil
}

// storedColumns lists the columns of a table, also those of fields that are gone here: another server may
// still have a version of the type with them. In the order of the table every version wants the same view.
func storedColumns(db *gorm.DB, table string) (columns []string, err error) {
	query := "SELECT name FROM pragma_table_info(?) ORDER BY cid"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? ORDER BY ordinal_position"
	}
	if err := db.Raw(query, table).Scan(&columns).Error; err != nil {
		return nil, fmt.Errorf("page: reading the columns of %s: %w", table, err)
	}
	return columns, nil
}
