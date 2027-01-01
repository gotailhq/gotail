package page

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strconv"

	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// A field of a page type can be a list of choices or of references: []Section, []media.ImageRef. GORM has no column for that, and asks for a tag with a serializer. But while
// it reads a type it also asks Path for clauses, before it comes to the fields below BasePage and says so.

// giveColumns makes a column with JSON for each such field that has no serializer: ["News","Sport"], and ["7","12"] for references. Tags such as
// column: and type: count as for any other field.
func giveColumns(s *schema.Schema) {
	_, isPage := reflect.New(s.ModelType).Interface().(PageInterface)
	for _, f := range s.Fields {
		if isList := f.IndirectFieldType.Kind() == reflect.Slice; f.DataType == "" && (isPage || isList) && f.TagSettings["CONSTRAINT"] == "" {
			// A story has a list of comments: AutoMigrate for the comments would make a constraint for that, and with it a table for the story.
			f.TagSettings["CONSTRAINT"] = "-"
		}
		if f.Serializer != nil || !f.Creatable && !f.Updatable && !f.Readable || !formfield.NeedsColumn(f.FieldType) {
			continue
		}
		if f.DBName == "" {
			f.DBName = prefixOf(f) + schema.NamingStrategy{IdentifierMaxLength: 64}.ColumnName(s.Table, f.Name)
		}
		if other := s.FieldsByDBName[f.DBName]; other == nil {
			s.DBNames = append(s.DBNames, f.DBName)
			s.FieldsByDBName[f.DBName] = f
		} else if other != f {
			continue
		}
		if f.DataType == "" {
			f.DataType, f.GORMDataType = schema.String, schema.String
		}
		f.NewValuePool = texts{}
		f.ValueOf = func(ctx context.Context, v reflect.Value) (any, bool) {
			list := f.ReflectValueOf(ctx, v)
			return formfield.ListText(list), list.IsZero()
		}
		f.Set = func(ctx context.Context, v reflect.Value, value any) error {
			if err := setList(f.ReflectValueOf(ctx, v), value); err != nil {
				return fmt.Errorf("the column %s: %w", f.DBName, err)
			}
			return nil
		}
	}
}

// prefixOf is what the tags embeddedPrefix: of the structs around f put before its column. GORM does it for fields that have a column already.
func prefixOf(f *schema.Field) (prefix string) {
	t := f.Schema.ModelType
	for _, name := range f.BindNames[:len(f.BindNames)-1] {
		around, _ := t.FieldByName(name)
		prefix += schema.ParseTagSetting(around.Tag.Get("gorm"), ";")["EMBEDDEDPREFIX"]
		t = formfield.Base(around.Type)
	}
	return prefix
}

// texts gives GORM something to read such a column into.
type texts struct{}

func (texts) Get() any { return new(sql.NullString) }
func (texts) Put(any)  {}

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
	case int64: // in a draft, of the one that was chosen before the field was a list
		value = strconv.FormatInt(x, 10)
	case float64:
		value = strconv.FormatFloat(x, 'f', -1, 64)
	}
	if text, ok := value.(string); ok {
		return formfield.SetStored(list, text)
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
