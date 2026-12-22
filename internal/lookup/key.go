package lookup

import (
	"fmt"
	"reflect"
	"slices"
	"sync"

	"gorm.io/gorm/schema"
)

// Key is where GORM finds the primary key of a model, which is a whole number.
type Key []int

func KeyOf(model any) (Key, error) {
	s, err := schema.Parse(model, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		return nil, err
	}
	f := s.PrioritizedPrimaryField
	if f == nil || f.FieldType.Kind() < reflect.Int || f.FieldType.Kind() > reflect.Uint64 || slices.Min(f.StructField.Index) < 0 {
		return nil, fmt.Errorf("%s needs a whole number as its primary key, such as ID uint", s.Name)
	}
	return f.StructField.Index, nil
}

func (k Key) Get(row any) uint {
	v := reflect.Indirect(reflect.ValueOf(row)).FieldByIndex(k)
	return uint(v.Convert(reflect.TypeFor[uint]()).Uint())
}

func (k Key) Set(row any, id uint) {
	v := reflect.ValueOf(row).Elem().FieldByIndex(k)
	v.Set(reflect.ValueOf(id).Convert(v.Type()))
}
