package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/formfield"
	"gotail.org/internal/refusal"
	"gotail.org/internal/unique"
)

// purpose is what the values of a form are for.
type purpose int

const (
	toPublish purpose = iota // or to save what has no draft
	toDraft                  // a block may be unfinished
	toShow                   // a preview goes without such a block
)

// bindForm is setFields for a whole form: it also refuses an empty required field. With
// partial set, one that was not sent may stay empty.
func bindForm(model any, vals map[string]string, reserved map[string]bool, partial bool) error {
	v := reflect.Indirect(reflect.ValueOf(model))
	required := formfield.Of(v.Type())
	required = slices.DeleteFunc(required, func(f reflect.StructField) bool {
		return reserved[formfield.Name(f)] || reserved[f.Name] || !formfield.Required(f, v.FieldByIndex(f.Index).IsZero())
	})
	if err := setFields(model, vals, reserved, toPublish); err != nil {
		return err
	}
	var names, labels []string
	for _, f := range required {
		name := formfield.Name(f)
		if _, sent := vals[name]; (sent || !partial) && formfield.Missing(f, v.FieldByIndex(f.Index)) {
			names, labels = append(names, name), append(labels, formfield.Label(f))
		}
	}
	if len(names) > 0 {
		return refusal.Missing(names, labels)
	}
	return nil
}

// setFields copies submitted values into model, except for the names in reserved. A field
// that was not sent keeps its value, because its form may hide it.
func setFields(model any, vals map[string]string, reserved map[string]bool, to purpose) error {
	v := reflect.Indirect(reflect.ValueOf(model))
	for _, f := range formfield.Of(v.Type()) {
		name := formfield.Name(f)
		text, sent := vals[name]
		if !sent || reserved[name] || reserved[f.Name] {
			continue
		}
		if err := setValue(f, v.FieldByIndex(f.Index), text, to); err != nil {
			return refusal.On(name, "%s %v.", formfield.Label(f), err)
		}
	}
	return nil
}

// showFields is setFields for a preview, while the form is being filled in: a value that could
// not be saved leaves its field as it was.
func showFields(model any, vals map[string]string) {
	v := reflect.Indirect(reflect.ValueOf(model))
	for _, f := range formfield.Of(v.Type()) {
		if text, sent := vals[formfield.Name(f)]; sent {
			_ = setValue(f, v.FieldByIndex(f.Index), text, toShow)
		}
	}
}

// setValue parses text into v, the value of field f. Its errors complete a sentence that
// starts with the field's label.
func setValue(f reflect.StructField, v reflect.Value, text string, to purpose) error {
	kind, old := controlOf(f), valueText(f, v)
	if kind == kindStream && text == "" || (kind == kindTime || kind == kindRichText) && text == old {
		return nil // nothing sent, or as it was: a time may have fractions, and a text what is not allowed any more
	}
	if v.Kind() == reflect.Pointer {
		if text == "" && kind != kindCheckbox || text == "0" && (kind == kindImage || kind == kindDocument || kind == kindSnippet || kind == kindPage) {
			v.SetZero()
			return nil
		}
		target := reflect.New(f.Type.Elem())
		if err := parseValue(f, kind, target.Elem(), text, old, to); err != nil {
			return err
		}
		v.Set(target)
		return nil
	}
	return parseValue(f, kind, v, text, old, to)
}

func parseValue(f reflect.StructField, kind string, v reflect.Value, text, old string, to purpose) error {
	switch {
	case kind == kindSelect && text != "" && text != old && !slices.ContainsFunc(formfield.Choices(f), func(c formfield.Choice) bool { return c.Value == text }):
		return fmt.Errorf("cannot be “%s”", text)
	case kind == kindChoices || kind == kindList:
		return parseList(f, v, text, old, to)
	case kind == kindTime:
		t, err := formfield.ParseTime(formfield.DateMode(f.Tag), text)
		if err == nil {
			v.Set(reflect.ValueOf(t))
		}
		return err
	case kind == kindStream:
		stream := reflect.New(v.Type())
		if err := json.Unmarshal([]byte(text), stream.Interface()); err != nil {
			return fmt.Errorf("is not valid: %w", err)
		}
		if s, ok := stream.Interface().(interface {
			Rewrite(streamfield.CanonicaliseFunc)
		}); ok {
			s.Rewrite(changeTexts(old, richtext.Limit))
		}
		if err := checkStream(stream.Interface(), to); err != nil {
			return fmt.Errorf("is not valid: %w", err)
		}
		v.Set(stream.Elem())
	case v.Kind() == reflect.String:
		col := columnOf(f)
		if col.size > 0 && utf8.RuneCountInString(text) > col.size {
			return fmt.Errorf("must be at most %d characters", col.size)
		}
		if col.json && !json.Valid([]byte(text)) {
			return errors.New("must be JSON")
		}
		if kind == kindRichText {
			text = richtext.Limit(text, formfield.Features(f))
		}
		v.SetString(text)
	case v.Kind() == reflect.Bool:
		v.SetBool(ticked(text))
	default:
		return parseNumber(f, v, strings.TrimSpace(text))
	}
	return nil
}

// parseList takes a choice that is gone from the code only if the field has had it. A draft may still have too few.
func parseList(f reflect.StructField, v reflect.Value, text, old string, to purpose) error {
	var chosen, had []string
	_, _ = json.Unmarshal([]byte(text), &chosen), json.Unmarshal([]byte(old), &had)
	for _, value := range chosen {
		if !formfield.IsRef(f.Type.Elem()) && !slices.Contains(had, value) && !slices.ContainsFunc(formfield.ChoicesOf(f.Type.Elem()), func(c formfield.Choice) bool { return c.Value == value }) {
			return fmt.Errorf("cannot be “%s”", value)
		}
	}
	min, max, _ := formfield.Limits(f)
	if n := float64(len(chosen)); max != nil && n > *max {
		return fmt.Errorf("cannot have more than %v", *max)
	} else if min != nil && n > 0 && n < *min && to == toPublish {
		return fmt.Errorf("needs at least %v", *min)
	}
	return formfield.SetList(v, text)
}

func checkStream(stream any, to purpose) error {
	if s, ok := stream.(interface{ ValidateDraft() error }); ok && to == toDraft {
		return s.ValidateDraft()
	}
	if s, ok := stream.(streamfield.Unfinished); ok && to == toShow {
		s.KeepValid()
		// Only the numbers of blocks may still be wrong. A type of the project's own can have
		// other rules.
		if reflect.TypeOf(stream).Elem().PkgPath() == reflect.TypeFor[streamfield.TypedBlock]().PkgPath() {
			return nil
		}
	}
	if s, ok := stream.(streamfield.ValidatableSchema); ok {
		return s.Validate()
	}
	return nil
}

// changeTexts lets change work on the texts of rich text blocks, but leaves a text alone that is in old.
func changeTexts(old string, change func(text string, allowed streamfield.Features) string) streamfield.CanonicaliseFunc {
	known := map[string]bool{}
	var collect func(v any)
	collect = func(v any) {
		switch v := v.(type) {
		case string:
			known[v] = true
		case []any:
			for _, inner := range v {
				collect(inner)
			}
		case map[string]any:
			for _, inner := range v {
				collect(inner)
			}
		}
	}
	var stored any
	_ = json.Unmarshal([]byte(old), &stored)
	collect(stored)

	var rewrite streamfield.CanonicaliseFunc
	rewrite = func(b streamfield.Block, raw json.RawMessage) json.RawMessage {
		if b == nil {
			return raw
		}
		if changed, ok := streamfield.Inside(b, raw, rewrite); ok {
			return changed
		}
		var text string
		view := streamfield.DescribeBlock(b)
		if view.Kind != "rich_text" || json.Unmarshal(streamfield.FlatPayload(b, raw), &text) != nil || known[text] {
			return raw
		}
		out, _ := json.Marshal(change(text, view.Features))
		return out
	}
	return rewrite
}

// column is what the column of a field can hold, with 0 for no limit.
type column struct {
	size             int // characters of a text, or bits of a whole number
	digits, decimals int
	json             bool
}

var (
	sizedColumn = regexp.MustCompile(`^(.*char.*|decimal|numeric)\s*\(\s*(\d+)\s*,?\s*(\d*)\s*\)`)
	wholeColumn = map[string]int{"smallint": 16, "int2": 16, "integer": 32, "int": 32, "int4": 32}
)

// columnOf reads the gorm tag of a field. SQLite would store what does not fit.
func columnOf(f reflect.StructField) column {
	number := func(text string) int {
		n, _ := strconv.Atoi(text)
		return n
	}
	tag := schema.ParseTagSetting(f.Tag.Get("gorm"), ";")
	name := strings.ToLower(tag["TYPE"])
	if name == "" {
		return column{size: number(tag["SIZE"]), digits: number(tag["PRECISION"]), decimals: number(tag["SCALE"])}
	}
	sized := sizedColumn.FindStringSubmatch(name)
	switch {
	case sized == nil:
		name, _, _ = strings.Cut(name, " ") // "text not null" is a text
		col := column{size: wholeColumn[name], json: strings.HasPrefix(name, "json")}
		if k := baseType(f.Type).Kind(); col.size > 0 && k >= reflect.Uint && k <= reflect.Uint64 {
			col.size-- // the bit of the sign
		}
		if name == "text" && controlOf(f) != kindRichText { // which has no limit of its own, and nobody counts tags
			col.size = number(tag["SIZE"])
		}
		return col
	case strings.Contains(sized[1], "char"):
		return column{size: number(sized[2])}
	}
	return column{digits: number(sized[2]), decimals: number(sized[3])}
}

var errNotWhole = errors.New("must be a whole number")

// parseNumber reads an empty text as 0 where that stands for none.
func parseNumber(f reflect.StructField, v reflect.Value, text string) error {
	if text == "" {
		if !formfield.Missing(f, reflect.Zero(v.Type())) {
			return errors.New("is required")
		}
		v.SetZero()
		return nil
	}
	n, err := strconv.ParseFloat(text, 64)
	switch {
	case !v.CanFloat() && (err != nil || n != math.Trunc(n)):
		return errNotWhole
	case err != nil || math.IsNaN(n) || math.IsInf(n, 0):
		return errors.New("must be a number")
	}
	col := columnOf(f)
	low, high := numberRange(v, col)
	min, max, _ := formfield.Limits(f)
	if min != nil {
		low = math.Max(low, *min)
	}
	if max != nil {
		high = math.Min(high, *max)
	}
	const largest = math.MaxInt64 // float64 has no such number, but the next one
	exact := func(n float64) string {
		switch {
		case v.CanFloat() || math.Abs(n) < largest:
			return strconv.FormatFloat(n, 'f', -1, 64)
		case n < 0:
			return fmt.Sprint(int64(math.MinInt64))
		}
		return fmt.Sprint(int64(largest))
	}
	if n < low {
		return fmt.Errorf("must be at least %s", exact(low))
	}
	if n > high {
		return fmt.Errorf("must be at most %s", exact(high))
	}
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(n, 'f', col.decimals, 64), 64)
	switch {
	case col.digits == 0 || rounded == n:
	case col.decimals == 0:
		return errNotWhole
	default:
		return fmt.Errorf("must be rounded to %s", strconv.FormatFloat(math.Pow10(-col.decimals), 'f', -1, 64))
	}
	switch {
	case v.CanFloat():
		v.SetFloat(n)
	case v.CanInt():
		i, err := strconv.ParseInt(text, 10, 64)
		if errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("must be at most %s", exact(high))
		} else if err != nil {
			return errNotWhole
		}
		v.SetInt(i)
	default:
		u, err := strconv.ParseUint(text, 10, 63)
		if errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("must be at most %s", exact(high))
		} else if err != nil {
			return errNotWhole
		}
		v.SetUint(u)
	}
	return nil
}

// numberRange is what fits in v and in its column.
func numberRange(v reflect.Value, col column) (low, high float64) {
	bits := v.Type().Bits()
	if col.size > 0 && !v.CanFloat() {
		bits = min(bits, col.size)
	}
	switch {
	case v.CanInt():
		low, high = -math.Ldexp(1, bits-1), math.Ldexp(1, bits-1)-1
	case v.CanUint():
		high = math.Ldexp(1, min(bits, 63)) - 1
	case bits == 32:
		low, high = -math.MaxFloat32, math.MaxFloat32
	default:
		low, high = -math.MaxFloat64, math.MaxFloat64
	}
	if col.digits > 0 {
		most := (math.Pow10(col.digits) - 1) / math.Pow10(col.decimals)
		low, high = math.Max(low, -most), math.Min(high, most)
	}
	return low, high
}

func ticked(checkbox string) bool { return checkbox == "1" || checkbox == "true" }

func saveForm(db *gorm.DB, item any, what string, isNew bool) error {
	if err := unique.Check(db, item, what, inTrashBin(db, item)); err != nil {
		return err
	}
	return keepZeros(db, item, func() error {
		if isNew { // it may have its id already, and Save would look for a row with that
			return cleancommit.ErrorOf(db.Create(item))
		}
		return cleancommit.ErrorOf(db.Save(item))
	})
}

// keepZeros runs store and then writes the zero values of item again. For a new row GORM
// replaces them with the column's default, so an unticked box would be stored as ticked. The key of a relation that the form
// does not show keeps the default.
func keepZeros(db *gorm.DB, item any, store func() error) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(item); err != nil {
		return err
	}
	zeros := map[string]any{}
	for _, f := range stmt.Schema.Fields {
		_, zero := f.ValueOf(db.Statement.Context, reflect.ValueOf(item).Elem())
		if zero && f.DefaultValueInterface != nil && !formfield.IsHiddenKey(stmt.Schema.ModelType, f.StructField) {
			zeros[f.DBName] = reflect.Zero(f.FieldType).Interface()
		}
	}
	if err := store(); err != nil || len(zeros) == 0 {
		return err
	}
	return db.Model(item).UpdateColumns(zeros).Error
}
