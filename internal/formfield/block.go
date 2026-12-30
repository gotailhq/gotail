package formfield

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"gorm.io/gorm/schema"
)

// OfBlock lists the fields of struct type t, a block. That is stored as JSON, so a field can be of any type, and the names of GORM's own
// fields are free. The tags json:"-" and gorm:"-" leave one out.
func OfBlock(t reflect.Type) (fields []reflect.StructField) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && f.Type.Kind() == reflect.Struct && name == "":
			for _, inner := range OfBlock(f.Type) {
				inner.Index = append([]int{i}, inner.Index...)
				fields = append(fields, inner)
			}
		case f.IsExported() && name != "-" && hasColumn(f):
			fields = append(fields, f)
		}
	}
	return fields
}

// BlockName is the name of a field in the stored JSON of a block: its json name, or else its Go name as that of a column.
func BlockName(f reflect.StructField) string {
	if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" {
		return name
	}
	return schema.NamingStrategy{IdentifierMaxLength: 64}.ColumnName("", f.Name)
}

// IsLong reports whether a text has several lines.
func IsLong(f reflect.StructField) bool { return strings.Contains(f.Tag.Get("gorm"), "type:text") }

var sizedText = regexp.MustCompile(`(?i)char.*\(\s*(\d+)`)

// MaxLength is the most characters that a text can have, or 0 for no limit.
func MaxLength(f reflect.StructField) int {
	size := option(f, "SIZE")
	if sized := sizedText.FindStringSubmatch(option(f, "TYPE")); sized != nil {
		size = sized[1]
	}
	n, _ := strconv.Atoi(size)
	return n
}

// Title is what people call a block: "Fact box" for "fact_box", and for "struct.fact_box".
func Title(typeID string) string {
	name := []rune(strings.ReplaceAll(typeID[strings.LastIndexByte(typeID, '.')+1:], "_", " "))
	if len(name) == 0 {
		return typeID
	}
	name[0] = unicode.ToUpper(name[0])
	return string(name)
}
