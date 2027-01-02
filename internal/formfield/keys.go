package formfield

import (
	"reflect"
	"slices"
	"sync"

	"gorm.io/gorm/schema"
)

// hiddenKeys has the keys of relations that are not in the form of a struct, by its type.
var hiddenKeys sync.Map

// HideKeys takes the keys of relations out of the form of struct type t, such as RoomID for Room *Room: an editor would see a bare number, and
// could type that of a room that is not there. A key stays when the project names it itself, when its type lets an editor choose, or when it
// has no pointer: PostgreSQL stores no row without a room then, and an editor could not make one.
func HideKeys(t reflect.Type, named ...string) {
	model, err := schema.Parse(reflect.New(t).Interface(), &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		return // the migration says what is wrong
	}
	var keys [][]int // where they are in t: an embedded struct may have a field of the same name
	for _, relation := range model.Relationships.BelongsTo {
		for _, ref := range relation.References {
			keys = append(keys, ref.ForeignKey.StructField.Index)
		}
	}
	hiddenKeys.Store(t, slices.DeleteFunc(withColumn(t), func(f reflect.StructField) bool {
		isNamed := slices.Contains(named, f.Name) || slices.Contains(named, Name(f))
		return !isAt(keys, f) || isNamed || f.Type.Kind() != reflect.Pointer || IsRef(Base(f.Type)) || HasChoices(Base(f.Type))
	}))
}

func isAt(places [][]int, f reflect.StructField) bool {
	return slices.ContainsFunc(places, func(at []int) bool { return slices.Equal(at, f.Index) })
}

// HiddenKeys are the fields that HideKeys has taken out of the form of t.
func HiddenKeys(t reflect.Type) []reflect.StructField {
	keys, _ := hiddenKeys.Load(t)
	fields, _ := keys.([]reflect.StructField)
	return fields
}

func IsHiddenKey(t reflect.Type, f reflect.StructField) bool {
	return slices.ContainsFunc(HiddenKeys(t), func(key reflect.StructField) bool { return slices.Equal(key.Index, f.Index) })
}
