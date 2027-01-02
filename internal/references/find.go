package references

import (
	"database/sql/driver"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
	"gotail.org/internal/instead"
)

// find lets a query ask for a list as for any other field. ada is a models.Author:
//
//	db.Where("authors", ada).Find(&stories)
//	db.Where("authors", []models.Author{ada, bo}).Find(&stories) // one of the two
//	db.Not("authors", ada).Find(&stories)
//	db.Where("topics", "News").Find(&stories)
//	db.Where("authors", db.Model(&models.Author{}).Where("town", "Odesa")).Find(&stories)
//
// GORM makes authors = ada of that, which the database could not compare. The conditions of a statement may belong to others as well, so it
// gets new ones.
func (b *Book) find(db *gorm.DB) {
	stmt := db.Statement
	if stmt.Schema == nil || db.Error != nil || stmt.SQL.Len() > 0 || !b.isKnown(stmt) {
		return
	}
	if slices.Contains(stmt.BuildClauses, "SET") && db.AddError(b.store(stmt)) != nil {
		return
	}
	c := stmt.Clauses["WHERE"]
	where, ok := c.Expression.(clause.Where)
	if !ok {
		return
	}
	exprs, err := b.changeAll(stmt, where.Exprs)
	if err != nil && db.DryRun { // GORM asks so for a query inside of another one, and forgets its errors, but not its values
		exprs, err = []clause.Expression{clause.Expr{SQL: "1 = ?", Vars: []any{wrong{err}}}}, nil
	}
	if db.AddError(err) != nil || exprs == nil {
		return
	}
	c.Expression = clause.Where{Exprs: exprs}
	stmt.Clauses["WHERE"] = c
}

// store turns a list in db.Model(&story).Update("authors", list) into JSON, as Create and Save do. GORM would write each of its values there.
func (b *Book) store(stmt *gorm.Statement) error {
	values, isMap := stmt.Dest.(map[string]any)
	if at, ok := stmt.Dest.(*map[string]any); ok && at != nil {
		values, isMap = *at, true
	}
	if !isMap {
		return nil
	}
	own := maps.Clone(values) // the project may use its map again
	for name, value := range values {
		f, v := stmt.Schema.LookUpField(name), reflect.ValueOf(value)
		if f == nil || f.Serializer == nil || b.listOf(stmt, f.DBName) == nil || !v.IsValid() {
			continue
		}
		if _, isExpression := value.(clause.Expression); isExpression || isStored(v) || v.Kind() == reflect.String && formfield.IsListText(v.String()) {
			continue
		}
		if v.Kind() != reflect.Slice || !v.CanConvert(f.FieldType) {
			return cannotHave(stmt, f, v.Type())
		}
		row := reflect.New(stmt.Schema.ModelType).Elem()
		f.ReflectValueOf(stmt.Context, row).Set(v.Convert(f.FieldType))
		own[name], _ = f.ValueOf(stmt.Context, row) // which writes itself as JSON, and GORM can give it to the struct of the project
	}
	stmt.Dest = own
	return nil
}

// wrong is a value that the database never gets.
type wrong struct{ error }

func (w wrong) Value() (driver.Value, error) { return nil, w.error }

// isKnown reports whether a model has a field for which there is something to do.
func (b *Book) isKnown(stmt *gorm.Statement) bool {
	if len(b.of(stmt)) > 0 {
		return true
	}
	for _, f := range stmt.Schema.Fields {
		if isList(f) || f.DBName != "" && formfield.IsRef(formfield.Base(f.FieldType)) {
			return true
		}
	}
	return false
}

// changeAll returns nil when nothing in the list has to change.
func (b *Book) changeAll(stmt *gorm.Statement, list []clause.Expression) (changed []clause.Expression, err error) {
	for i, e := range list {
		now, err := b.change(stmt, e)
		if err != nil {
			return nil, err
		}
		if now == nil {
			continue
		}
		if changed == nil {
			changed = append([]clause.Expression(nil), list...)
		}
		changed[i] = now
	}
	return changed, nil
}

func (b *Book) change(stmt *gorm.Statement, e clause.Expression) (clause.Expression, error) {
	within := func(list []clause.Expression, make func(list []clause.Expression) clause.Expression) (clause.Expression, error) {
		changed, err := b.changeAll(stmt, list)
		if changed == nil || err != nil {
			return nil, err
		}
		return make(changed), nil
	}
	switch e := e.(type) {
	case clause.Eq:
		return b.is(stmt, e.Column, e.Value, e)
	case clause.IN:
		return b.is(stmt, e.Column, e.Values, e)
	case clause.Neq:
		now, err := b.is(stmt, e.Column, e.Value, clause.Eq(e))
		if now == nil || err != nil {
			return nil, err
		}
		return clause.Not(now), nil
	case clause.AndConditions:
		return within(e.Exprs, func(list []clause.Expression) clause.Expression { return clause.AndConditions{Exprs: list} })
	case clause.OrConditions:
		return within(e.Exprs, func(list []clause.Expression) clause.Expression { return clause.OrConditions{Exprs: list} })
	case clause.NotConditions:
		return within(e.Exprs, func(list []clause.Expression) clause.Expression { return clause.NotConditions{Exprs: list} })
	case clause.Expr:
		return nil, b.refuse(stmt, e.SQL)
	case clause.NamedExpr:
		return nil, b.refuse(stmt, e.SQL)
	}
	return nil, nil
}

// is changes column = value.
func (b *Book) is(stmt *gorm.Statement, column, value any, e clause.Expression) (clause.Expression, error) {
	name := ""
	switch c := column.(type) {
	case string:
		of := ""
		if name = c; strings.Count(c, ".") == 1 {
			of, name, _ = strings.Cut(c, ".")
		}
		if of != "" && of != stmt.Table && of != stmt.Schema.Table {
			return nil, nil
		}
	case clause.Column:
		if name = c.Name; c.Raw || c.Table != "" && c.Table != clause.CurrentTable && c.Table != stmt.Table {
			return nil, nil
		}
	}
	name = strings.Trim(name, "`\"")
	query, isQuery := value.(*gorm.DB)
	if f := b.listOf(stmt, name); f != nil {
		if isQuery {
			ids, err := idsOf(stmt, f, query)
			return HasOneOf(stmt.Schema, f, ids), err
		}
		if value == nil {
			return Has{key: keyOf(stmt.Schema), owner: stmt.Schema.Table, field: f.DBName, isEmpty: true}, nil
		}
		values, err := b.valuesOf(stmt, f, reflect.ValueOf(value))
		return Has{key: keyOf(stmt.Schema), owner: stmt.Schema.Table, field: f.DBName, values: values}, err
	}
	f := stmt.Schema.LookUpField(name)
	if f != nil && isList(f) && b.known.Load() != nil && value != nil && !isStored(reflect.ValueOf(value)) {
		return nil, fmt.Errorf("gotail: %s isn't registered, so GoTail can't look into its list %s: register it, for example with app.RegisterSnippet", stmt.Schema.ModelType, f.DBName)
	}
	// One reference is a column as any other, but it has a number and not a whole author.
	if f == nil || f.DBName == "" || !formfield.IsRef(formfield.Base(f.FieldType)) || !isQuery && !hasStructs(reflect.ValueOf(value)) {
		return nil, nil
	}
	own := clause.Column{Table: clause.CurrentTable, Name: f.DBName}
	if isQuery {
		ids, err := idsOf(stmt, f, query)
		return clause.Expr{SQL: "? IN (?)", Vars: []any{own, ids}}, err
	}
	values, err := b.valuesOf(stmt, f, reflect.ValueOf(value))
	return clause.IN{Column: own, Values: values}, err
}

// idsOf is a query whose rows are the values to look for. One that selects nothing is about the rows of its model, so it gets their keys.
func idsOf(stmt *gorm.Statement, f *schema.Field, query *gorm.DB) (*gorm.DB, error) {
	of, target := query.Statement, TargetOf(formfield.One(f.FieldType))
	selected := of.Clauses["SELECT"].Expression
	if _, hasRun := selected.(clause.Select); hasRun { // GORM leaves it there
		selected = nil
	}
	switch {
	case query.Error != nil || selected != nil || len(of.Selects) == 1 || of.SQL.Len() > 0:
		return query, query.Error
	case target == "" || len(of.Selects) > 1: // of which PostgreSQL would take the first
		return nil, fmt.Errorf("gotail: the query for %s needs a Select with one column", f.DBName)
	case of.Model == nil:
		return nil, fmt.Errorf("gotail: the query for %s needs a Model, or a Select with one column", f.DBName)
	}
	s, err := instead.SchemaOf(query, of.Model)
	if err != nil {
		return nil, err
	}
	if s.Table != target || s.PrioritizedPrimaryField == nil {
		return nil, cannotHave(stmt, f, s.ModelType)
	}
	return query.Session(&gorm.Session{}).Select("?", clause.PrimaryColumn), nil // whoever has made the query may use it again
}

func cannotHave(stmt *gorm.Statement, f *schema.Field, t reflect.Type) error {
	return fmt.Errorf("gotail: %s cannot have a %s in %s", stmt.Schema.ModelType, t, f.DBName)
}

func keyOf(s *schema.Schema) clause.Column {
	return clause.Column{Table: clause.CurrentTable, Name: s.PrioritizedPrimaryField.DBName}
}

// listOf finds a list of a model. A page.BasePage stands for the pages of all types, and has those of every type.
func (b *Book) listOf(stmt *gorm.Statement, name string) *schema.Field {
	all := b.of(stmt)
	if len(all) == 0 {
		return nil
	}
	if f := stmt.Schema.LookUpField(name); f != nil {
		if isList(f) {
			return f
		}
		return nil
	}
	for _, l := range all {
		for _, f := range l.fields {
			if f.DBName == name {
				return f
			}
		}
	}
	return nil
}

// hasStructs reports whether v is a row of a model, or a list of rows or of references, and not the value of a column.
func hasStructs(v reflect.Value) bool {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		return false
	}
	t := v.Type()
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		if all, isAny := v.Interface().([]any); isAny { // what GORM makes of a list in a map
			return slices.ContainsFunc(all, func(one any) bool { return hasStructs(reflect.ValueOf(one)) })
		}
		if formfield.IsRef(t.Elem()) { // story.Authors, which GORM would write as one value
			return true
		}
		for t = t.Elem(); t.Kind() == reflect.Pointer; {
			t = t.Elem()
		}
	}
	return t.Kind() == reflect.Struct && !t.Implements(reflect.TypeFor[driver.Valuer]()) && !reflect.PointerTo(t).Implements(reflect.TypeFor[driver.Valuer]()) &&
		t != reflect.TypeFor[gorm.DB]()
}

// isStored reports whether v is what GORM makes of a list with a tag for JSON in a struct: db.Where(&Story{Topics: topics}).
func isStored(v reflect.Value) bool {
	_, hasValue := v.Interface().(driver.Valuer)
	return hasValue && reflect.Indirect(v).Kind() == reflect.Struct
}

// valuesOf writes what somebody looks for as the table has it: an author by their ID, a choice by its value.
func (b *Book) valuesOf(stmt *gorm.Statement, f *schema.Field, v reflect.Value) (values []any, err error) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, nil // nobody has nothing in a list
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return nil, nil
	}
	refuse := func() ([]any, error) { return nil, cannotHave(stmt, f, v.Type()) }
	if isStored(v) {
		stored, err := v.Interface().(driver.Valuer).Value()
		if err != nil {
			return nil, err
		}
		return b.valuesOf(stmt, f, reflect.ValueOf(stored))
	}
	switch {
	case v.Kind() == reflect.Slice || v.Kind() == reflect.Array:
		for i := range v.Len() {
			some, err := b.valuesOf(stmt, f, v.Index(i))
			if err != nil {
				return nil, err
			}
			values = append(values, some...)
		}
		return values, nil
	case v.Kind() == reflect.Struct && hasStructs(v):
		s, err := instead.SchemaOf(stmt.DB, reflect.New(v.Type()).Interface())
		if err != nil || s.PrioritizedPrimaryField == nil || s.Table != TargetOf(formfield.One(f.FieldType)) {
			return refuse()
		}
		id, _ := s.PrioritizedPrimaryField.ValueOf(stmt.Context, v)
		return []any{fmt.Sprint(id)}, nil
	case v.Kind() == reflect.String && formfield.IsListText(v.String()): // what GORM makes of a list in a struct
		list := reflect.New(reflect.SliceOf(formfield.One(f.FieldType))).Elem()
		if err := formfield.SetList(list, v.String()); err != nil {
			return refuse()
		}
		return b.valuesOf(stmt, f, list)
	case v.Kind() == reflect.String || v.CanInt() || v.CanUint() || v.CanFloat():
		if !isList(f) {
			return []any{formfield.ChoiceValue(v)}, nil
		}
		return []any{textOf(f, v)}, nil
	}
	return refuse()
}

var (
	patterns sync.Map // by the column
	texts    = regexp.MustCompile("'[^']*'")
	selects  = regexp.MustCompile("(?i)\\bselect\\b")
)

// refuse says what is wrong with "authors = ?", which GORM hands to the database as it is: that would find nothing, and nobody would know why.
func (b *Book) refuse(stmt *gorm.Statement, sql string) error {
	query := texts.ReplaceAllString(sql, "''")
	if selects.MatchString(query) { // it may speak of a column in another table
		return nil
	}
	for _, l := range b.of(stmt) {
		for _, f := range l.fields {
			if !strings.Contains(query, f.DBName) || b.listOf(stmt, f.DBName) == nil {
				continue
			}
			pattern, ok := patterns.Load(f.DBName)
			if !ok {
				pattern, _ = patterns.LoadOrStore(f.DBName, regexp.MustCompile("(?i)(?:^|[^\\w.\"`])(?:[\"`]?(\\w+)[\"`]?\\.)?[\"`]?"+regexp.QuoteMeta(f.DBName)+"[\"`]?\\s*(?:=|<>|!=|(?:not\\s+)?in\\b)"))
			}
			for _, found := range pattern.(*regexp.Regexp).FindAllStringSubmatch(query, -1) {
				if of := found[1]; of == "" || strings.EqualFold(of, stmt.Table) || strings.EqualFold(of, stmt.Schema.Table) {
					return fmt.Errorf("gotail: %[1]s is a list, and the database cannot compare it with one value: write db.Where(%[1]q, …) instead of %[2]q, and db.Where(%[1]q, nil) for an empty one", f.DBName, sql)
				}
			}
		}
	}
	return nil
}

// Has is the condition for rows with one of some values in a list.
type Has struct {
	key          clause.Column
	owner, field string
	values       []any
	isEmpty      bool     // or for those with none at all
	ids          *gorm.DB // or for what this query finds
}

// HasOneOf is the condition for a list with something that a query finds. That has one column.
func HasOneOf(s *schema.Schema, f *schema.Field, ids *gorm.DB) Has {
	return Has{key: keyOf(s), owner: s.Table, field: f.DBName, ids: ids}
}

// NegationBuild is for db.Not with several conditions, which GORM turns around one by one.
func (h Has) NegationBuild(b clause.Builder) {
	_, _ = b.WriteString("NOT ")
	h.Build(b)
}

func (h Has) Build(b clause.Builder) {
	if !h.isEmpty && h.ids == nil && len(h.values) == 0 {
		_, _ = b.WriteString("1 = 0")
		return
	}
	b.WriteQuoted(h.key)
	if h.isEmpty {
		_, _ = b.WriteString(" NOT")
	}
	_, _ = b.WriteString(" IN (SELECT owner_id FROM " + table + " WHERE owner_table = ")
	b.AddVar(b, h.owner)
	_, _ = b.WriteString(" AND field = ")
	b.AddVar(b, h.field)
	switch {
	case h.ids != nil:
		_, _ = b.WriteString(" AND value IN (WITH gotail_found(id) AS ") // which names its column, whatever the query calls that
		b.AddVar(b, []any{h.ids})
		_, _ = b.WriteString(" SELECT CAST(id AS TEXT) FROM gotail_found)")
	case !h.isEmpty:
		_, _ = b.WriteString(" AND value IN ")
		b.AddVar(b, h.values)
	}
	_ = b.WriteByte(')')
}
