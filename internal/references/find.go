package references

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"regexp"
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
//
// GORM makes authors = ada of that, which the database could not compare. The conditions of a statement may belong to others as well, so it
// gets new ones.
func (b *Book) find(db *gorm.DB) {
	stmt := db.Statement
	if stmt.Schema == nil || db.Error != nil || stmt.SQL.Len() > 0 || !b.isKnown(stmt.Schema) {
		return
	}
	c := stmt.Clauses["WHERE"]
	where, ok := c.Expression.(clause.Where)
	if !ok {
		return
	}
	exprs, err := b.changeAll(stmt, where.Exprs)
	if db.AddError(err) != nil || exprs == nil {
		return
	}
	c.Expression = clause.Where{Exprs: exprs}
	stmt.Clauses["WHERE"] = c
}

// isKnown reports whether a model has a field for which there is something to do.
func (b *Book) isKnown(s *schema.Schema) bool {
	if len(b.known.Load().owners[s.Table]) > 0 {
		return true
	}
	for _, f := range s.Fields {
		if f.DBName != "" && formfield.IsRef(formfield.Base(f.FieldType)) {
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
	if f := b.listOf(stmt.Schema, name); f != nil {
		if value == nil {
			return Has{key: keyOf(stmt.Schema), owner: stmt.Schema.Table, field: f.DBName, isEmpty: true}, nil
		}
		values, err := b.valuesOf(stmt, f, reflect.ValueOf(value))
		return Has{key: keyOf(stmt.Schema), owner: stmt.Schema.Table, field: f.DBName, values: values}, err
	}
	// One reference is a column as any other, but it has a number and not a whole author.
	f := stmt.Schema.LookUpField(name)
	if v := reflect.ValueOf(value); f == nil || f.DBName == "" || !formfield.IsRef(formfield.Base(f.FieldType)) || !hasStructs(v) {
		return nil, nil
	}
	values, err := b.valuesOf(stmt, f, reflect.ValueOf(value))
	if err != nil {
		return nil, err
	}
	return clause.IN{Column: clause.Column{Table: clause.CurrentTable, Name: f.DBName}, Values: values}, nil
}

func keyOf(s *schema.Schema) clause.Column {
	return clause.Column{Table: clause.CurrentTable, Name: s.PrioritizedPrimaryField.DBName}
}

// listOf finds a list of a model. A page.BasePage stands for the pages of all types, and has those of every type.
func (b *Book) listOf(s *schema.Schema, name string) *schema.Field {
	all := b.known.Load().owners[s.Table]
	if len(all) == 0 {
		return nil
	}
	if f := s.LookUpField(name); f != nil {
		if f.DBName != "" && formfield.IsList(f.FieldType) {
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

// hasStructs reports whether v is a row of a model, or a list of them, and not the value of a column.
func hasStructs(v reflect.Value) bool {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		return false
	}
	t := v.Type()
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		for t = t.Elem(); t.Kind() == reflect.Pointer; {
			t = t.Elem()
		}
	}
	return t.Kind() == reflect.Struct && !t.Implements(reflect.TypeFor[driver.Valuer]()) && !reflect.PointerTo(t).Implements(reflect.TypeFor[driver.Valuer]()) &&
		t != reflect.TypeFor[gorm.DB]()
}

// valuesOf writes what somebody looks for as the table has it: an author by their ID, a choice by its value.
func (b *Book) valuesOf(stmt *gorm.Statement, f *schema.Field, v reflect.Value) (values []any, err error) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, nil // nobody has nothing in a list
		}
		v = v.Elem()
	}
	refuse := func() ([]any, error) {
		return nil, fmt.Errorf("gotail: %s cannot have a %s in %s", stmt.Schema.ModelType, v.Type(), f.DBName)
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
		if err != nil || s.PrioritizedPrimaryField == nil || s.Table != b.targetOf(formfield.One(f.FieldType)) {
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
		return []any{formfield.ChoiceValue(v)}, nil
	}
	return refuse()
}

var patterns sync.Map // by the column

// refuse says what is wrong with "authors = ?", which GORM hands to the database as it is: that would find nothing, and nobody would know why.
func (b *Book) refuse(stmt *gorm.Statement, query string) error {
	for _, l := range b.known.Load().owners[stmt.Schema.Table] {
		for _, f := range l.fields {
			_, isJSON := f.Serializer.(schema.JSONSerializer)
			if isOwn := !formfield.NeedsColumn(f.FieldType) || f.Serializer != nil && !isJSON; isOwn || !strings.Contains(query, f.DBName) || b.listOf(stmt.Schema, f.DBName) == nil {
				continue // what the project stores in its own way it can also compare
			}
			pattern, ok := patterns.Load(f.DBName)
			if !ok {
				pattern, _ = patterns.LoadOrStore(f.DBName, regexp.MustCompile("(?i)(^|[^\\w])"+regexp.QuoteMeta(f.DBName)+"[\"`]?\\s*(=|<>|!=|(not\\s+)?in\\b)"))
			}
			if pattern.(*regexp.Regexp).MatchString(query) {
				return fmt.Errorf("gotail: %[1]s is a list, and the database cannot compare it with one value: write db.Where(%[1]q, …) instead of %[2]q", f.DBName, query)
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
	ids          *gorm.DB // or for what this query finds, by its column id
}

// HasOneOf is the condition for a list that refers to something that a query finds. The query has a column id.
func HasOneOf(s *schema.Schema, f *schema.Field, ids *gorm.DB) Has {
	return Has{key: keyOf(s), owner: s.Table, field: f.DBName, ids: ids}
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
		_, _ = b.WriteString(" AND value IN (SELECT CAST(found.id AS TEXT) FROM ")
		b.AddVar(b, []any{h.ids})
		_, _ = b.WriteString(" AS found)")
	case !h.isEmpty:
		_, _ = b.WriteString(" AND value IN ")
		b.AddVar(b, h.values)
	}
	_ = b.WriteByte(')')
}
