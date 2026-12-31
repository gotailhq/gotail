package page

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/versioning"
	"gotail.org/internal/formfield"
)

// Revision is a scope for a state of a page that visitors do not see. Without an ID it is the newest one, with the changes that are not
// online yet:
//
//	db.Scopes(page.Revision()).Save(&story)      // visitors do not see this
//	db.Scopes(page.Revision()).First(&story, 12) // as its editors see it
//	db.Save(&story)                              // and now it is online
//
// With the ID of a versioning.Revision it reads the page as it was then:
//
//	db.Scopes(page.Revision(7)).First(&story, 12)
//
// Conditions still look at what is online.
func Revision(id ...uint) func(db *gorm.DB) *gorm.DB {
	of := state{isNewest: len(id) == 0}
	if !of.isNewest {
		of.id = id[0]
	}
	return func(db *gorm.DB) *gorm.DB { return db.Set(stateKey, of) }
}

const stateKey = "gotail:state" // a setting of a statement

type state struct {
	isNewest bool
	id       uint // of a revision
}

func stateOf(db *gorm.DB) (state, bool) {
	set, _ := db.Get(stateKey)
	of, ok := set.(state)
	return of, ok
}

// read lets a query for whole pages get other content than what is online.
func (of state) read(stmt *gorm.Statement) error {
	into := reflect.TypeOf(stmt.Dest)
	for into != nil && (into.Kind() == reflect.Pointer || into.Kind() == reflect.Slice) {
		into = into.Elem()
	}
	if into != stmt.Schema.ModelType {
		if _, isCount := stmt.Dest.(*int64); isCount {
			return nil
		}
		return errors.New("page: Revision reads whole pages: First, Take or Find")
	}
	stmt.ConnPool = &inState{stmt.ConnPool, stmt, of}
	return nil
}

// inState is the connection of such a query. GORM fills the pages from its rows, so these get the other content on their way.
type inState struct {
	gorm.ConnPool
	stmt *gorm.Statement
	of   state
}

func (c *inState) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	db := c.stmt.DB.Session(&gorm.Session{NewDB: true}).Set("gotail:page", true).Session(&gorm.Session{Context: ctx})
	db.Statement.ConnPool = c.ConnPool
	columns, pages, err := c.pages(ctx, db, query, args)
	if err != nil {
		return nil, err
	}
	changed := given{columns: columns}
	for _, p := range pages {
		if p.GetBasePage().ID == 0 {
			return nil, errors.New("page: Revision needs the ID of the page: leave out Select")
		}
		if err := c.of.apply(ctx, db, p); err != nil {
			return nil, err
		}
		row := make([]driver.Value, len(columns))
		for i, name := range columns {
			f := c.stmt.Schema.LookUpField(name)
			if f == nil {
				continue
			}
			v, _ := f.ValueOf(ctx, reflect.ValueOf(p).Elem())
			if row[i], err = driver.DefaultParameterConverter.ConvertValue(v); err != nil {
				return nil, fmt.Errorf("page: %s of a revision: %w", name, err)
			}
		}
		changed.rows = append(changed.rows, row)
	}
	return memory.QueryContext(ctx, "", changed)
}

// pages reads what the query finds, all of it before anything else is asked: there may be only one connection.
func (c *inState) pages(ctx context.Context, db *gorm.DB, query string, args []any) (columns []string, pages []PageInterface, err error) {
	rows, err := c.ConnPool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	if columns, err = rows.Columns(); err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		p := reflect.New(c.stmt.Schema.ModelType).Interface().(PageInterface)
		if err := db.ScanRows(rows, p); err != nil {
			return nil, nil, err
		}
		pages = append(pages, p)
	}
	return columns, pages, errors.Join(rows.Err(), rows.Close())
}

func (of state) apply(ctx context.Context, db *gorm.DB, p PageInterface) error {
	id := p.GetBasePage().ID
	if of.isNewest {
		var found []pageDraft
		if err := db.Where("page_id = ?", id).Limit(1).Find(&found).Error; err != nil || len(found) == 0 {
			return err
		}
		return setContent(ctx, db, p, found[0].Data)
	}
	var found []versioning.Revision
	if err := db.Where("id = ? AND content_type = ? AND object_id = ?", of.id, p.ContentType(), id).Limit(1).Find(&found).Error; err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("page: %q has no revision %d", p.GetBasePage().Title, of.id)
	}
	return fromRevision(p, found[0].Data)
}

// fromRevision gives p the content of a revision: the values of its form in the admin. What the revision does not know stays.
func fromRevision(p PageInterface, data versioning.Snapshot) error {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return fmt.Errorf("page: reading a revision: %w", err)
	}
	set := func(f reflect.StructField, in reflect.Value, name string) error {
		raw, ok := values[name]
		if !ok {
			return nil
		}
		if err := setFromForm(f, in.FieldByIndex(f.Index), raw); err != nil {
			return fmt.Errorf("page: reading %s of a revision: %w", name, err)
		}
		return nil
	}
	base := reflect.ValueOf(p.GetBasePage()).Elem()
	for _, pair := range frameworkFormFields {
		if f, ok := base.Type().FieldByName(pair[1]); ok {
			if err := set(f, base, pair[0]); err != nil {
				return err
			}
		}
	}
	own := reflect.ValueOf(p).Elem()
	for _, f := range formfield.Of(own.Type()) {
		if err := set(f, own, formfield.Name(f)); err != nil {
			return err
		}
	}
	return nil
}

// setFromForm sets v to a value as the edit form of the admin has it: blocks are JSON, and everything else is a text.
func setFromForm(f reflect.StructField, v reflect.Value, raw json.RawMessage) error {
	var text string
	isText := json.Unmarshal(raw, &text) == nil && string(raw) != "null"
	if v.Kind() == reflect.Pointer {
		isNumber := v.Type().Elem().Kind() >= reflect.Int && v.Type().Elem().Kind() <= reflect.Uint64
		if string(raw) == "null" || isText && (text == "" || text == "0" && isNumber && v.Type().Elem().PkgPath() != "" && len(formfield.Choices(f)) == 0) { // no picture is chosen
			v.SetZero()
			return nil
		}
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	if !isText {
		return json.Unmarshal(raw, v.Addr().Interface())
	}
	if formfield.IsList(v.Type()) {
		return formfield.SetStored(v, text)
	}
	if _, isTime := v.Interface().(time.Time); isTime {
		t, err := formfield.ParseTime(formfield.DateMode(f.Tag), text)
		v.Set(reflect.ValueOf(t))
		return err
	}
	text = strings.TrimSpace(text)
	switch {
	case v.Kind() == reflect.String:
		_ = json.Unmarshal(raw, &text) // with its spaces
		v.SetString(text)
	case v.Kind() == reflect.Bool:
		v.SetBool(text == "1" || text == "true")
	case text == "":
		v.SetZero()
	case v.CanInt():
		n, err := strconv.ParseInt(text, 10, v.Type().Bits())
		v.SetInt(n)
		return err
	case v.CanUint():
		n, err := strconv.ParseUint(text, 10, v.Type().Bits())
		v.SetUint(n)
		return err
	case v.CanFloat():
		n, err := strconv.ParseFloat(text, v.Type().Bits())
		v.SetFloat(n)
		return err
	default:
		return json.Unmarshal([]byte(text), v.Addr().Interface())
	}
	return nil
}

// recordRevision adds what code has saved to the history of the page, as the admin does it.
func recordRevision(ctx context.Context, tx *gorm.DB, p PageInterface) error {
	base, by := p.GetBasePage(), uint(0)
	if session := auth.SessionFrom(ctx); session != nil {
		by = session.UserID
	}
	status := "draft"
	if base.Live {
		status = "published + draft"
		if !base.HasUnpublishedChanges {
			status = "published"
		}
	}
	data, columns := toRevision(tx, p)
	rev, err := versioning.NewStore(tx).CreateRevision(ctx, base.ContentType, base.ID, data, by, "Saved by a program", status)
	if err != nil {
		return err
	}
	maps.DeleteFunc(columns, func(name, column string) bool { return rev.ColumnOf(name, tx.NamingStrategy) == column })
	if len(columns) > 0 {
		others, _ := json.Marshal(columns)
		if err := tx.Model(rev).UpdateColumn("columns", versioning.Snapshot(others)).Error; err != nil {
			return err
		}
	}
	return tx.Model(&BasePage{}).Where("id = ?", base.ID).UpdateColumn("latest_revision_id", rev.ID).Error
}

// toRevision returns what the form of the admin has of p, and the columns of its own fields.
func toRevision(db *gorm.DB, p PageInterface) (data map[string]any, columns map[string]string) {
	content, promote := EditPanels(p)
	inForm := map[string]bool{"title": true}
	for _, panel := range append(slices.Clone(content), promote...) {
		for _, name := range panel.Fields {
			if name, ok := FieldName(p, name); ok {
				inForm[name] = true
			}
		}
	}
	data, columns = map[string]any{}, map[string]string{}
	base := reflect.ValueOf(p.GetBasePage()).Elem()
	for _, pair := range frameworkFormFields {
		if f, ok := base.Type().FieldByName(pair[1]); ok && (len(promote) == 0 || inForm[pair[0]]) {
			data[pair[0]] = toForm(f, base.FieldByIndex(f.Index))
		}
	}
	stmt, own := &gorm.Statement{DB: db}, reflect.ValueOf(p).Elem()
	_ = stmt.Parse(p) // without the columns, only a renamed field is not found later
	for _, f := range formfield.Of(own.Type()) {
		name := formfield.Name(f)
		if inNew, inStored := formfield.Writes(f); !inNew && !inStored || len(content) > 0 && !inForm[name] {
			continue
		}
		data[name] = toForm(f, own.FieldByIndex(f.Index))
		if stmt.Schema != nil {
			if stored := stmt.Schema.LookUpField(f.Name); stored != nil {
				columns[name] = stored.DBName
			}
		}
	}
	return data, columns
}

// toForm is the opposite of setFromForm.
func toForm(f reflect.StructField, v reflect.Value) any {
	if t := formfield.Base(f.Type); t.Kind() >= reflect.Int && t.Kind() <= reflect.Float64 && !formfield.IsRef(t) && formfield.Missing(f, v) {
		return "" // and not 0, which nobody has typed or chosen
	}
	isStream := reflect.PointerTo(formfield.Base(f.Type)).Implements(reflect.TypeFor[json.Unmarshaler]()) && formfield.Base(f.Type).Kind() == reflect.Struct && formfield.Base(f.Type) != reflect.TypeFor[time.Time]()
	if v.Kind() == reflect.Pointer {
		if v.IsNil() && !isStream {
			return ""
		}
		if v.IsNil() {
			v = reflect.New(v.Type().Elem())
		}
		v = v.Elem()
	}
	if isStream {
		stream := reflect.New(v.Type())
		stream.Elem().Set(v)
		if s, ok := stream.Interface().(interface{ KeepKnown() }); ok {
			s.KeepKnown()
		}
		raw, _ := json.Marshal(stream.Interface())
		return json.RawMessage(raw)
	}
	if t, isTime := v.Interface().(time.Time); isTime {
		switch mode := formfield.DateMode(f.Tag); {
		case t.IsZero():
			return ""
		case mode == "datetime":
			return t.Local().Format(time.RFC3339) // the server may be in another time zone by the next time
		default:
			return t.Format(formfield.TimeLayouts[mode][0])
		}
	}
	switch {
	case formfield.IsList(v.Type()):
		return formfield.ListText(v)
	case v.Kind() == reflect.String:
		return v.String()
	case v.Kind() == reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case v.CanInt():
		return strconv.FormatInt(v.Int(), 10)
	case v.CanUint():
		return strconv.FormatUint(v.Uint(), 10)
	}
	return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits())
}

// memory is a database that answers with the rows it is asked with.
var memory = sql.OpenDB(connector{})

type given struct {
	columns []string
	rows    [][]driver.Value
}

func (g *given) Columns() []string { return g.columns }
func (g *given) Close() error      { return nil }
func (g *given) Next(dest []driver.Value) error {
	if len(g.rows) == 0 {
		return io.EOF
	}
	copy(dest, g.rows[0])
	g.rows = g.rows[1:]
	return nil
}

type connector struct{}

func (connector) Connect(context.Context) (driver.Conn, error) { return connector{}, nil }
func (connector) Driver() driver.Driver                        { return nil }
func (connector) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (connector) Close() error                                 { return nil }
func (connector) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (connector) CheckNamedValue(*driver.NamedValue) error     { return nil }
func (connector) QueryContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Rows, error) {
	rows := args[0].Value.(given)
	return &rows, nil
}
