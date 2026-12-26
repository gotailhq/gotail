// Package stored keeps the value of a database column as JSON.
package stored

import (
	"context"
	"database/sql/driver"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm/schema"
)

// Value is what a database stores in a column. Plain JSON would lose the type.
type Value struct {
	Int   *int64     `json:",omitempty"`
	Float *float     `json:",omitempty"`
	Bool  *bool      `json:",omitempty"`
	Text  *string    `json:",omitempty"`
	Raw   *[]byte    `json:",omitempty"` // a text that is not valid UTF-8, which JSON would change
	Bytes *[]byte    `json:",omitempty"`
	Time  *time.Time `json:",omitempty"`
}

// float is written as "NaN" or "+Inf" where JSON has no number for it.
type float float64

func (f float) MarshalJSON() ([]byte, error) {
	text := strconv.FormatFloat(float64(f), 'g', -1, 64)
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		text = `"` + text + `"`
	}
	return []byte(text), nil
}

func (f *float) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	*f = float(n)
	return err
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
		return Value{Float: new(float(x))}, nil
	case bool:
		return Value{Bool: &x}, nil
	case string:
		if !utf8.ValidString(x) {
			return Value{Raw: new([]byte(x))}, nil
		}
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
		return float64(*v.Float)
	case v.Bool != nil:
		return *v.Bool
	case v.Text != nil:
		return *v.Text
	case v.Raw != nil:
		return string(*v.Raw)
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
	if v.Int != nil && f.IndirectFieldType.Kind() == reflect.String { // it is a number no more, and GORM would take 65 for an A
		return f.Set(ctx, row, strconv.FormatInt(*v.Int, 10))
	}
	return f.Set(ctx, row, v.Any())
}
