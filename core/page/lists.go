package page

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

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
	if isPage && s.ModelType != basePageType {
		sayTables(s)
	}
	for _, f := range s.Fields {
		if isList := f.IndirectFieldType.Kind() == reflect.Slice; f.DataType == "" && (isPage || isList) {
			f.TagSettings["CONSTRAINT"] = constraintOf(s, f)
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

// sayTables tells GORM what of a page type is in the table of all pages. When the comments of a project refer to a story, its AutoMigrate for
// them sees to the table of the story as well, and would give that of all pages the own fields of a story.
func sayTables(s *schema.Schema) {
	own := schema.Schema{Name: s.Name, Table: s.Table, ModelType: s.ModelType}
	for _, f := range s.Fields {
		isRow := f.DataType == "" && !formfield.IsList(f.FieldType) &&
			(f.IndirectFieldType.Kind() == reflect.Slice || f.IndirectFieldType.Kind() == reflect.Struct && !hasKeyOf(s, f))
		switch {
		case slices.Contains(f.BindNames, basePageType.Name()):
			if f.PrimaryKey { // whoever refers to a story refers to a page
				f.Schema = storedPage()
			}
		case !isRow: // the key of such a list is in the table of the rows, which GORM may make
			f.IgnoreMigration = true
			// A writer with Stories []Story would get a foreign key for writer_id in the table of all pages, which does not have it. Only
			// columns are said to be elsewhere, or GORM would take a field such as Next *Story for the other side of its relation.
			if f.DBName != "" {
				f.Schema = &own
			}
			for _, setting := range []string{"INDEX", "UNIQUEINDEX", "CHECK"} {
				delete(f.TagSettings, setting)
			}
		}
	}
}

// constraintOf says what becomes of the rows in f when their page is gone for good: nothing, unless a tag says more. That may also be the one
// in the rows, such as Story Story `gorm:"constraint:OnDelete:CASCADE"` in a comment, which GORM does not ask when the story has a list of them.
func constraintOf(s *schema.Schema, f *schema.Field) string {
	constraint := cmp.Or(f.TagSettings["CONSTRAINT"], constraintInRows(s, f), "-")
	first, _, _ := strings.Cut(constraint, ",")
	if isNamed := !strings.Contains(first, ":"); isNamed || f.TagSettings["MANY2MANY"] != "" {
		return constraint
	}
	// All pages are in one table, so GORM has the same name for the comments of a story and for those of an event.
	return schema.NamingStrategy{}.ColumnName("", "fk_"+s.Name+f.Name) + "," + constraint
}

func constraintInRows(s *schema.Schema, f *schema.Field) string {
	rows := f.IndirectFieldType
	if rows.Kind() == reflect.Slice {
		rows = formfield.Base(rows.Elem())
	}
	if rows.Kind() != reflect.Struct {
		return ""
	}
	keyOf := func(tag map[string]string, name string) string {
		return schema.NamingStrategy{}.ColumnName("", cmp.Or(tag["FOREIGNKEY"], name+"ID"))
	}
	for _, back := range reflect.VisibleFields(rows) {
		tag := schema.ParseTagSetting(back.Tag.Get("gorm"), ";")
		if formfield.Base(back.Type) == s.ModelType && keyOf(tag, back.Name) == keyOf(f.TagSettings, s.Name) {
			return tag["CONSTRAINT"]
		}
	}
	return ""
}

// hasKeyOf reports whether a page type has the key of a row that it refers to, such as AuthorID for the field Author.
func hasKeyOf(s *schema.Schema, f *schema.Field) bool {
	key := cmp.Or(f.TagSettings["FOREIGNKEY"], f.Name+"ID")
	return s.LookUpField(strings.TrimSpace(strings.Split(key, ",")[0])) != nil
}

var storedPage = sync.OnceValue(func() *schema.Schema {
	s, err := schema.Parse(&BasePage{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		panic(err) // it is ours
	}
	return s
})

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
