// Package stored keeps the value of a database column as JSON.
package stored

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm/schema"

	"gotail.org/internal/formfield"
)

// Value is what a database stores in a column. Plain JSON would lose the type.
type Value struct {
	Int   *int64     `json:",omitempty"`
	Float *float     `json:",omitempty"`
	Bool  *bool      `json:",omitempty"`
	Text  *string    `json:",omitempty"`
	JSON  *string    `json:",omitempty"` // a text from a column with JSON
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
	case v.JSON != nil:
		return *v.JSON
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

// WithTime returns v with another moment in it, if it has one.
func (v Value) WithTime(change func(time.Time) time.Time) Value {
	if v.Time != nil {
		v.Time = new(change(*v.Time))
	}
	return v
}

// OfJSON is Of for a column with JSON.
func OfJSON(v any) (Value, error) {
	value, err := Of(v)
	if value.Text != nil {
		value = Value{JSON: value.Text}
	}
	return value, err
}

// forJSON returns the value for a field with JSON, or for any other. A text that becomes JSON is one in quotes there, even if it looks like
// a number, but blocks stay blocks.
func (v Value) forJSON(isJSON bool) any {
	switch {
	case isJSON && v.Text != nil:
		if first := strings.TrimLeft(*v.Text, " \t\r\n"); (strings.HasPrefix(first, "{") || strings.HasPrefix(first, "[")) && json.Valid([]byte(first)) {
			return *v.Text
		}
		quoted, _ := json.Marshal(*v.Text)
		return string(quoted)
	case !isJSON && v.JSON != nil:
		var text *string
		switch err := json.Unmarshal([]byte(*v.JSON), &text); {
		case err == nil && text == nil: // null
			return nil
		case err == nil:
			return *text
		}
	}
	return v.Any()
}

// IsJSON reports whether the column of f has JSON.
func IsJSON(f *schema.Field) bool {
	return strings.Contains(strings.ToLower(string(f.DataType)), "json")
}

// SetOn sets the field f of row, a struct. The field may have got another type since.
func (v Value) SetOn(ctx context.Context, f *schema.Field, row reflect.Value) error {
	if f.Serializer != nil {
		return v.setSerialized(ctx, f, row)
	}
	kind := f.IndirectFieldType.Kind()
	if one, ok := reflect.New(f.IndirectFieldType).Interface().(sql.Scanner); ok && v.Any() != nil && (kind <= reflect.Float64 || kind == reflect.String) {
		if err := one.Scan(v.Any()); err != nil { // it may be 2 in Go and "gold" in the database, and GORM would not ask
			return err
		}
		return f.Set(ctx, row, one)
	}
	value := converted(v.forJSON(IsJSON(f)), kind)
	if n, isFloat := value.(float64); isFloat && isWhole(kind) {
		return fmt.Errorf("%v is no whole number", n) // GORM would cut it
	}
	if text, isText := value.(string); isText && formfield.HasChoices(f.IndirectFieldType) && formfield.IsListText(text) {
		return fmt.Errorf("%s is a list", text)
	}
	return f.Set(ctx, row, value)
}

// setSerialized is SetOn for a field with a serializer. One choice or reference from before the field was a list is the first of it. GORM
// empties a field that it cannot read, and here it keeps what it has.
func (v Value) setSerialized(ctx context.Context, f *schema.Field, row reflect.Value) error {
	field, was := f.ReflectValueOf(ctx, row), reflect.New(f.FieldType).Elem()
	was.Set(field)
	err := f.Serializer.Scan(ctx, f, row, v.Any())
	if err == nil {
		return nil
	}
	if _, inJSON := f.Serializer.(schema.JSONSerializer); inJSON && formfield.NeedsColumn(f.FieldType) && formfield.SetStored(was, fmt.Sprint(v.Any())) == nil {
		err = nil
	}
	field.Set(was)
	return err
}

func isWhole(kind reflect.Kind) bool { return kind >= reflect.Int && kind <= reflect.Uintptr }

// converted makes of value what a database does when its column gets another type. GORM would take 65 for an A, and 19.75 for 20.
func converted(value any, kind reflect.Kind) any {
	switch x := value.(type) {
	case int64:
		if kind == reflect.String {
			return strconv.FormatInt(x, 10)
		}
	case float64:
		switch {
		case kind == reflect.String:
			return strconv.FormatFloat(x, 'f', -1, 64)
		case isWhole(kind) && x == math.Trunc(x) && math.Abs(x) < 1<<53:
			return int64(x)
		}
	case bool:
		switch {
		case kind == reflect.String:
			return strconv.FormatBool(x)
		case isWhole(kind) && x:
			return int64(1)
		case isWhole(kind):
			return int64(0)
		}
	case time.Time:
		if kind == reflect.String && x.Equal(x.Truncate(24*time.Hour)) {
			return x.Format(time.DateOnly)
		} else if kind == reflect.String {
			return x.Format("2006-01-02 15:04:05.999999-07:00")
		}
	case string:
		switch {
		case isWhole(kind):
			if n, err := strconv.ParseInt(x, 10, 64); err == nil {
				return n
			}
			if n, err := strconv.ParseFloat(x, 64); err == nil && n == math.Trunc(n) { // PostgreSQL has numbers like 3.00
				return converted(n, kind)
			}
		case kind == reflect.Float32, kind == reflect.Float64:
			if n, err := strconv.ParseFloat(x, 64); err == nil {
				return n
			}
		case kind == reflect.Bool:
			if b, err := strconv.ParseBool(x); err == nil {
				return b
			}
		}
	}
	return value
}
