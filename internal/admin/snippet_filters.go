package admin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/core/snippet"
	"gotail.org/internal/formfield"
)

// kindOwn is a filter that a project has made of a condition. It is on or off.
const kindOwn = "own"

// narrowed lists the filters of a type, and lets query find only what the address asks for: ?status=open&status=sent&ordered=7-days.
func (s *Server) narrowed(r *http.Request, reg *snippet.Registration, of *schema.Schema, query **gorm.DB) ([]FieldView, error) {
	views := []FieldView{}
	for _, filter := range reg.Filters() {
		f, hasField := formfield.FindAny(of.ModelType, filter.Field)
		view := FieldView{Name: filter.Param(), Label: filter.Name, Kind: kindOwn}
		if hasField {
			view = filterView(f, filter)
		}
		views = append(views, view)
		values := slices.DeleteFunc(slices.Clone(r.URL.Query()[view.Name]), func(v string) bool { return v == "" })
		if len(values) == 0 {
			continue
		}
		if !hasField {
			*query = found(*query, s.DB.WithContext(r.Context()), reg, filter)
			continue
		}
		condition, err := s.hasOneOf(f, of.LookUpField(f.Name).DBName, values)
		if err != nil {
			return nil, fmt.Errorf("the filter “%s” %w", view.Label, err)
		}
		*query = (*query).Where(condition)
	}
	return views, nil
}

// found lets query find only what the condition of a filter does. That is in a query of its own, where it may have an Or or a Joins.
func found(query, db *gorm.DB, reg *snippet.Registration, filter snippet.Filter) *gorm.DB {
	return query.Where("? IN (?)", clause.PrimaryColumn, db.Model(reg.New()).Select("?", clause.PrimaryColumn).Scopes(filter.Where))
}

// TryFilters asks the database for no rows with every condition, so that a mistake in one shows at the start, and not when an editor turns
// the filter on.
func TryFilters(db *gorm.DB) error {
	// For a filter such as “Mine”, which asks who is signed in: in the admin somebody always is.
	db = db.WithContext(auth.WithSession(db.Statement.Context, &auth.Session{}))
	for _, reg := range snippet.AllSnippets() {
		for _, filter := range reg.Filters() {
			if filter.Where == nil {
				continue
			}
			row := reg.New()
			if err := found(db.Model(row), db, reg, filter).Limit(0).Find(row).Error; err != nil {
				return fmt.Errorf("the filter “%s” of %s: %w", filter.Name, reflect.TypeOf(row).Elem(), err)
			}
		}
	}
	return nil
}

func filterView(f reflect.StructField, filter snippet.Filter) FieldView {
	view := FieldView{Name: filter.Param(), Label: cmp.Or(filter.Name, formfield.Label(f)), Kind: controlOf(f)}
	switch view.Kind {
	case kindSelect, kindChoices:
		for _, c := range formfield.ChoicesOf(formfield.One(f.Type)) {
			view.Options = append(view.Options, Option{Value: c.Value, Label: c.Label})
		}
	case kindList:
		view.Kind = kindOfRef(f.Type.Elem())
		view.describeRefs(f, view.Kind)
	case kindImage, kindDocument, kindSnippet, kindPage:
		view.describeRefs(f, view.Kind)
	}
	view.LiveOnly = false // an entry may refer to a draft
	return view
}

// hasOneOf is the condition for a field that has one of these values, as the address has them.
func (s *Server) hasOneOf(f reflect.StructField, column string, values []string) (any, error) {
	named := clause.Column{Table: clause.CurrentTable, Name: column}
	switch kind := controlOf(f); kind {
	case kindCheckbox:
		return clause.Expr{SQL: "COALESCE(?, ?) = ?", Vars: []any{named, false, values[0] == "yes"}}, nil
	case kindTime:
		from, to, err := daysOf(values[0], formfield.DateMode(f.Tag) == "date")
		if err != nil {
			return nil, err
		}
		return s.between(f, named, from, to), nil
	case kindChoices, kindList: // see package references
		if formfield.IsOwnList(f) {
			found := s.DB.Where("1 = 0")
			for _, value := range values {
				found = found.Or("',' || CAST(? AS TEXT) || ',' LIKE ?", named, "%,"+value+",%")
			}
			return found, nil
		}
		return clause.IN{Column: named, Values: anys(values)}, nil
	}
	var all []any
	for _, value := range values {
		one, err := choiceOf(f, value)
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return clause.IN{Column: named, Values: all}, nil
}

// choiceOf is a value of the type of a field, or of one in its list.
func choiceOf(f reflect.StructField, text string) (any, error) {
	one := reflect.New(formfield.One(f.Type)).Elem()
	value, _ := json.Marshal(text)
	err := formfield.SetChoice(one, value)
	return one.Interface(), err
}

// between finds the times of a field from one moment to another, and that no more. Each of them may be empty.
func (s *Server) between(f reflect.StructField, column clause.Column, from, to time.Time) clause.Expression {
	at := "?"
	if mode := formfield.DateMode(f.Tag); s.DB.Dialector.Name() == "sqlite" && mode != "date" && mode != "time" {
		at = "julianday(?)" // SQLite has a text there, in the time zone that code has given it. A day without a time has none.
	}
	var in []clause.Expression
	if !from.IsZero() {
		in = append(in, clause.Expr{SQL: at + " >= " + at, Vars: []any{column, from}})
	}
	if !to.IsZero() {
		in = append(in, clause.Expr{SQL: at + " < " + at, Vars: []any{column, to}})
	}
	return clause.And(in...)
}

// daysOf reads "today", "7-days", which are the last seven with today, or "2026-12-01..2026-12-31", where one side may be missing. to is the
// midnight after the last day. A field with the tag date is a day in UTC, and any other one is in the time zone of the server, as the list
// shows it.
func daysOf(text string, isDate bool) (from, to time.Time, err error) {
	zone := time.Local
	if isDate {
		zone = time.UTC
	}
	if last, ok := map[string]int{"today": 1, "7-days": 7, "30-days": 30}[text]; ok {
		year, month, day := time.Now().Date()
		return time.Date(year, month, day+1-last, 0, 0, 0, 0, zone), time.Date(year, month, day+1, 0, 0, 0, 0, zone), nil
	}
	first, last, ok := strings.Cut(text, "..")
	if ok && first != "" {
		from, err = time.ParseInLocation(time.DateOnly, first, zone)
	}
	if ok && last != "" && err == nil {
		to, err = time.ParseInLocation(time.DateOnly, last, zone)
		to = to.AddDate(0, 0, 1)
	}
	if !ok || err != nil || from.IsZero() && to.IsZero() {
		return from, to, fmt.Errorf("cannot be “%s”", text)
	}
	return from, to, nil
}
