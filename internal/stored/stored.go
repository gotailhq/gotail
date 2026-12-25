// Package stored keeps the value of a database column as JSON.
package stored

import (
	"context"
	"database/sql/driver"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm/schema"
)

// Value is what a database stores in a column. Plain JSON would lose the type.
type Value struct {
	Int   *int64     `json:",omitempty"`
	Float *float64   `json:",omitempty"`
	Bool  *bool      `json:",omitempty"`
	Text  *string    `json:",omitempty"`
	Bytes *[]byte    `json:",omitempty"`
	Time  *time.Time `json:",omitempty"`
}

// Of takes what a driver reads, or what one can give to it.
func Of(v any) (Value, error) {
	v, err := driver.DefaultParameterConverter.ConvertValue(v)
	if err != nil {
		return Value{}, err
	}
	switch x := v.(type) {
	case nil:
		return Value{}, nil
	case int64:
		return Value{Int: &x}, nil
	case float64:
		return Value{Float: &x}, nil
	case bool:
		return Value{Bool: &x}, nil
	case string:
		return Value{Text: &x}, nil
	case []byte:
		return Value{Bytes: &x}, nil
	case time.Time:
		if _, offset := x.Zone(); offset%60 != 0 { // of a year long ago; JSON would round it
			x = x.UTC()
		}
		return Value{Time: &x}, nil
	default:
		return Value{}, fmt.Errorf("unsupported type %T", v)
	}
}

// Any returns the value for a driver.
func (v Value) Any() any {
	switch {
	case v.Int != nil:
		return *v.Int
	case v.Float != nil:
		return *v.Float
	case v.Bool != nil:
		return *v.Bool
	case v.Text != nil:
		return *v.Text
	case v.Bytes != nil:
		return *v.Bytes
	case v.Time != nil:
		return *v.Time
	default:
		return nil
	}
}

func (v Value) Equal(o Value) bool {
	if v.Time != nil && o.Time != nil {
		return v.Time.Equal(*o.Time)
	}
	return reflect.DeepEqual(v, o)
}

// SetOn sets the field f of row, a struct.
func (v Value) SetOn(ctx context.Context, f *schema.Field, row reflect.Value) error {
	if f.Serializer != nil {
		return f.Serializer.Scan(ctx, f, row, v.Any())
	}
	return f.Set(ctx, row, v.Any())
}
