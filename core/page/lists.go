package page

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// A field of a page type can be a list of choices, []Section. GORM has no column for that, and asks for a tag with a serializer. But while
// it reads a type it also asks Path for clauses, before it comes to the fields below BasePage and says so.

// giveColumns makes a column with JSON for each such field that has none yet: ["News","Sport"].
func giveColumns(s *schema.Schema) {
	for _, f := range s.Fields {
		if f.DataType != "" || f.GORMDataType != "" || !formfield.IsList(f.FieldType) {
			continue
		}
		if f.DBName == "" {
			f.DBName = schema.NamingStrategy{IdentifierMaxLength: 64}.ColumnName(s.Table, f.Name)
		}
		if s.FieldsByDBName[f.DBName] != nil {
			continue
		}
		f.DataType, f.GORMDataType = schema.String, schema.String
		s.DBNames = append(s.DBNames, f.DBName)
		s.FieldsByDBName[f.DBName] = f
		f.NewValuePool = texts{}
		f.ValueOf = func(ctx context.Context, v reflect.Value) (any, bool) {
			list := f.ReflectValueOf(ctx, v)
			return listText(list), list.IsZero()
		}
		f.Set = func(ctx context.Context, v reflect.Value, value any) error {
			if err := setList(f.ReflectValueOf(ctx, v), value); err != nil {
				return fmt.Errorf("the column %s: %w", f.DBName, err)
			}
			return nil
		}
	}
}

// texts gives GORM something to read such a column into.
type texts struct{}

func (texts) Get() any { return new(sql.NullString) }
func (texts) Put(any)  {}

func listText(list reflect.Value) string {
	if list.Len() == 0 {
		return "[]"
	}
	var out bytes.Buffer
	text := json.NewEncoder(&out)
	text.SetEscapeHTML(false) // or a query for "Sea & sun" would not find it
	_ = text.Encode(list.Interface())
	return strings.TrimSpace(out.String())
}

// setList takes a list, or the JSON of one, from the database or from a project.
func setList(list reflect.Value, value any) error {
	switch x := value.(type) {
	case nil:
		list.SetZero()
		return nil
	case *sql.NullString:
		value = x.String
	case []byte:
		value = string(x)
	}
	if text, ok := value.(string); ok {
		if list.SetZero(); text == "" || text == "[]" {
			return nil
		}
		return json.Unmarshal([]byte(text), list.Addr().Interface())
	}
	v := reflect.Indirect(reflect.ValueOf(value))
	if !v.IsValid() {
		list.SetZero()
		return nil
	}
	if !v.CanConvert(list.Type()) {
		return fmt.Errorf("a %T is no %s", value, list.Type())
	}
	list.Set(v.Convert(list.Type()))
	return nil
}

// ownerID is the key of the table with the fields of a page type, which has no Path in it.
type ownerID uint

func (ownerID) CreateClauses(f *schema.Field) []clause.Interface {
	giveColumns(f.Schema)
	return nil
}
