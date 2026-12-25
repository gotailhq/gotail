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
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
	"gotail.org/internal/refusal"
	"gotail.org/internal/unique"
)

// FieldView describes one form field for the admin's React app. Kind is the control to
// show. AllowedBlocks lists the block types a stream field accepts.
type FieldView struct {
	Name          string                  `json:"name"`
	Label         string                  `json:"label"`
	Kind          string                  `json:"kind"`
	Value         string                  `json:"value,omitempty"`
	Checked       bool                    `json:"checked,omitempty"`
	Options       []Option                `json:"options,omitempty"`
	HelpText      string                  `json:"help_text,omitempty"`
	Required      bool                    `json:"required,omitempty"`
	AllowedBlocks []streamfield.BlockView `json:"allowed_blocks,omitempty"`
	SnippetTable  string                  `json:"snippet_table,omitempty"` // typed snippet refs
	// IsParent marks the page field that says where a page goes, which may be the top level.
	IsParent bool `json:"is_parent,omitempty"`
	// Tab is the page editor's tab, Content or Promote. Other forms leave it empty.
	Tab      string   `json:"tab,omitempty"`
	Group    string   `json:"group,omitempty"`     // panel heading; consecutive fields share one
	DateMode string   `json:"date_mode,omitempty"` // time fields: date | datetime (default) | time
	MinValue *float64 `json:"min,omitempty"`       // number fields: declared bounds/step
	MaxValue *float64 `json:"max,omitempty"`
	Step     *float64 `json:"step,omitempty"`
	// MaxLength is how many characters a text may have, or 0 for any number.
	MaxLength int                  `json:"max_length,omitempty"`
	Features  streamfield.Features `json:"features,omitzero"` // rich text: what the editor offers
}

// Option is one choice of a select control.
type Option struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Selected bool   `json:"selected,omitempty"`
}

// The controls that edit a model's fields.
const (
	kindText     = "text"
	kindTextarea = "textarea"
	kindNumber   = "number"
	kindCheckbox = "checkbox"
	kindTime     = "datetime"
	kindStream   = "stream"
	kindRichText = "rich_text"
	kindImage    = "image"
	kindDocument = "document"
	kindSnippet  = "snippet"
)

// snippetRef is implemented by every snippet.Ref.
type snippetRef interface {
	SnippetTable() string
	ID() uint
}

// modelField is a form field of a model, which panels may also name by its Go name.
type modelField struct {
	FieldView
	GoName string
}

func modelFields(model any) []modelField {
	v := reflect.Indirect(reflect.ValueOf(model))
	fields := formfield.Of(v.Type())
	out := make([]modelField, 0, len(fields))
	for _, f := range fields {
		fv := FieldView{
			Name:     formfield.Name(f),
			Label:    formfield.Label(f),
			HelpText: f.Tag.Get("help"),
			Kind:     controlOf(f),
			Value:    valueText(f, v.FieldByIndex(f.Index)),
			Required: formfield.Required(f, v.FieldByIndex(f.Index).IsZero()),
		}
		zero := reflect.Zero(baseType(f.Type)).Interface()
		switch fv.Kind {
		case kindText, kindTextarea:
			fv.MaxLength = columnOf(f).size
		case kindCheckbox:
			fv.Checked = fv.Value == "true"
		case kindNumber:
			fv.MinValue, fv.MaxValue, fv.Step = numberParams(f)
			if k := baseType(f.Type).Kind(); fv.Step == nil && k != reflect.Float32 && k != reflect.Float64 {
				fv.Step = new(1.0)
			}
		case kindTime:
			fv.DateMode = dateMode(f)
		case kindRichText:
			fv.Features = formfield.Features(f)
		case kindSnippet:
			fv.SnippetTable = zero.(snippetRef).SnippetTable()
		case kindStream:
			fv.AllowedBlocks = []streamfield.BlockView{}
			if s, ok := zero.(streamfield.DescribableSchema); ok {
				for _, b := range s.AllowedBlocks() {
					fv.AllowedBlocks = append(fv.AllowedBlocks, streamfield.DescribeBlock(b))
				}
			}
		}
		out = append(out, modelField{FieldView: fv, GoName: f.Name})
	}
	return out
}

func baseType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

func controlOf(f reflect.StructField) string {
	t := baseType(f.Type)
	if _, ok := reflect.Zero(t).Interface().(snippetRef); ok {
		return kindSnippet
	}
	switch t {
	case reflect.TypeOf(richtext.RichText("")):
		return kindRichText
	case reflect.TypeOf(media.ImageRef(0)):
		return kindImage
	case reflect.TypeOf(media.DocumentRef(0)):
		return kindDocument
	case reflect.TypeOf(time.Time{}):
		return kindTime
	}
	switch t.Kind() {
	case reflect.String:
		if strings.Contains(f.Tag.Get("gorm"), "type:text") {
			return kindTextarea
		}
		return kindText
	case reflect.Bool:
		return kindCheckbox
	case reflect.Struct:
		return kindStream
	}
	return kindNumber
}

// dateMode is "date", "time" or else "datetime", which is in the time zone of the server.
func dateMode(f reflect.StructField) string {
	if tag := f.Tag.Get("gotail"); tag == "date" || tag == "time" {
		return tag
	}
	return "datetime"
}

// timeLayouts holds the accepted forms of each date mode. Values are written in the first.
var timeLayouts = map[string][]string{
	"date":     {"2006-01-02"},
	"time":     {"15:04", "15:04:05"},
	"datetime": {"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"},
}

// numberParams reads a gotail tag like "min=0,max=5,step=0.01". min and max are enforced
// on save; step only steers the control. Malformed pairs are ignored.
func numberParams(f reflect.StructField) (min, max, step *float64) {
	for _, part := range strings.Split(f.Tag.Get("gotail"), ",") {
		name, text, _ := strings.Cut(part, "=")
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(name) {
		case "min":
			min = &n
		case "max":
			max = &n
		case "step":
			step = &n
		}
	}
	return min, max, step
}

// valueText is a field's value the way its control sends it back.
func valueText(f reflect.StructField, v reflect.Value) string {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() && controlOf(f) != kindStream {
			return ""
		}
		v = reflect.Indirect(v)
		if !v.IsValid() {
			v = reflect.Zero(f.Type.Elem())
		}
	}
	switch x := v.Interface().(type) {
	case snippetRef:
		return fmt.Sprint(x.ID())
	case time.Time:
		if x.IsZero() {
			return ""
		}
		mode := dateMode(f)
		if mode == "datetime" {
			x = x.Local()
		}
		return x.Format(timeLayouts[mode][0])
	}
	switch {
	case v.Kind() == reflect.String:
		return v.String()
	case v.CanFloat():
		return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits())
	case v.Kind() == reflect.Struct:
		b, _ := json.Marshal(v.Interface())
		return string(b)
	}
	return fmt.Sprint(v.Interface())
}

func ticked(checkbox string) bool { return checkbox == "1" || checkbox == "true" }

// setValue parses text into v, the value of field f. Its errors complete a sentence that
// starts with the field's label. A StreamField that is unfinished gets its valid blocks.
func setValue(f reflect.StructField, v reflect.Value, text string, unfinished bool) error {
	kind, old := controlOf(f), valueText(f, v)
	if kind == kindStream && text == "" || (kind == kindTime || kind == kindRichText) && text == old {
		return nil // nothing sent, or as it was: a time may have fractions, and a text what is not allowed any more
	}
	if v.Kind() == reflect.Pointer {
		if text == "" && kind != kindCheckbox {
			v.SetZero()
			return nil
		}
		target := reflect.New(f.Type.Elem())
		if err := parseValue(f, kind, target.Elem(), text, old, unfinished); err != nil {
			return err
		}
		v.Set(target)
		return nil
	}
	return parseValue(f, kind, v, text, old, unfinished)
}

func parseValue(f reflect.StructField, kind string, v reflect.Value, text, old string, unfinished bool) error {
	switch {
	case kind == kindTime:
		return parseTime(dateMode(f), v, text)
	case kind == kindStream:
		stream := reflect.New(v.Type())
		if err := json.Unmarshal([]byte(text), stream.Interface()); err != nil {
			return fmt.Errorf("is not valid: %w", err)
		}
		if s, ok := stream.Interface().(interface {
			Rewrite(streamfield.CanonicaliseFunc)
		}); ok {
			s.Rewrite(limitTexts(old))
		}
		if s, ok := stream.Interface().(streamfield.Unfinished); ok && unfinished {
			s.KeepValid()
			// Only the numbers of blocks may still be wrong. A type of the project's own can
			// have other rules.
			unfinished = v.Type().PkgPath() == reflect.TypeFor[streamfield.TypedBlock]().PkgPath()
		}
		if s, ok := stream.Interface().(streamfield.ValidatableSchema); ok && !unfinished {
			if err := s.Validate(); err != nil {
				return fmt.Errorf("is not valid: %w", err)
			}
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

// limitTexts takes out of rich text blocks what they do not allow, but leaves a text alone that is in old.
func limitTexts(old string) streamfield.CanonicaliseFunc {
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

	var limit streamfield.CanonicaliseFunc
	limit = func(b streamfield.Block, raw json.RawMessage) json.RawMessage {
		if nested, ok := b.(streamfield.NestedCanonicaliser); ok {
			return nested.CanonicaliseNested(raw, limit)
		}
		if b == nil {
			return raw
		}
		var text string
		allowed := streamfield.DescribeBlock(b).Features
		if allowed.IsAll() || json.Unmarshal(streamfield.FlatPayload(b, raw), &text) != nil || known[text] {
			return raw
		}
		out, _ := json.Marshal(richtext.Limit(text, allowed))
		return out
	}
	return limit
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
		col := column{size: wholeColumn[name], json: strings.HasPrefix(name, "json")}
		if k := baseType(f.Type).Kind(); col.size > 0 && k >= reflect.Uint && k <= reflect.Uint64 {
			col.size-- // the bit of the sign
		}
		return col
	case strings.Contains(sized[1], "char"):
		return column{size: number(sized[2])}
	}
	return column{digits: number(sized[2]), decimals: number(sized[3])}
}

var errNotWhole = errors.New("must be a whole number")

// parseNumber reads an empty text as 0. Ids are numbers too, with 0 for none.
func parseNumber(f reflect.StructField, v reflect.Value, text string) error {
	if text == "" {
		text = "0"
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
	min, max, _ := numberParams(f)
	if min != nil {
		low = math.Max(low, *min)
	}
	if max != nil {
		high = math.Min(high, *max)
	}
	if n < low {
		return fmt.Errorf("must be at least %s", strconv.FormatFloat(low, 'f', -1, 64))
	}
	if n > high {
		return fmt.Errorf("must be at most %s", strconv.FormatFloat(high, 'f', -1, 64))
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
		if err != nil {
			return errNotWhole
		}
		v.SetInt(i)
	default:
		u, err := strconv.ParseUint(text, 10, 63)
		if err != nil {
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

// parseTime stores a time without a date on 2000-01-01: in year 1, midnight would be the
// zero time, which stands for no value.
func parseTime(mode string, v reflect.Value, text string) error {
	if text == "" {
		v.SetZero()
		return nil
	}
	zone := time.UTC
	if mode == "datetime" {
		zone = time.Local
	}
	for _, layout := range timeLayouts[mode] {
		t, err := time.ParseInLocation(layout, text, zone)
		if err != nil {
			continue
		}
		if mode == "time" {
			t = t.AddDate(2000, 0, 0)
		}
		v.Set(reflect.ValueOf(t))
		return nil
	}
	if mode == "datetime" {
		return errors.New("must be a date and time")
	}
	return fmt.Errorf("must be a %s", mode)
}

// setFields copies submitted values into model, except for the names in reserved. A field
// that was not sent keeps its value, because its form may hide it.
func setFields(model any, vals map[string]string, reserved map[string]bool) error {
	v := reflect.Indirect(reflect.ValueOf(model))
	for _, f := range formfield.Of(v.Type()) {
		name := formfield.Name(f)
		text, sent := vals[name]
		if !sent || reserved[name] || reserved[f.Name] {
			continue
		}
		if err := setValue(f, v.FieldByIndex(f.Index), text, false); err != nil {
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
			_ = setValue(f, v.FieldByIndex(f.Index), text, true)
		}
	}
}

// bindForm is setFields for a whole form: it also refuses an empty required field. With
// partial set, one that was not sent may stay empty.
func bindForm(model any, vals map[string]string, reserved map[string]bool, partial bool) error {
	v := reflect.Indirect(reflect.ValueOf(model))
	required := formfield.Of(v.Type())
	required = slices.DeleteFunc(required, func(f reflect.StructField) bool {
		return reserved[formfield.Name(f)] || reserved[f.Name] || !formfield.Required(f, v.FieldByIndex(f.Index).IsZero())
	})
	if err := setFields(model, vals, reserved); err != nil {
		return err
	}
	for _, f := range required {
		name := formfield.Name(f)
		if _, sent := vals[name]; (sent || !partial) && v.FieldByIndex(f.Index).IsZero() {
			return refusal.On(name, "%s is required.", formfield.Label(f))
		}
	}
	return nil
}

// modelExtraFields returns the fields a project's own model adds to a form of the
// framework. The names in reserved belong to that form.
func modelExtraFields(model any, reserved map[string]bool) []FieldView {
	out := []FieldView{}
	for _, f := range modelFields(model) {
		if !reserved[f.Name] && !reserved[f.GoName] {
			out = append(out, f.FieldView)
		}
	}
	return out
}

func saveForm(db *gorm.DB, item any) error {
	if err := unique.Check(db, item, "entry"); err != nil {
		return err
	}
	return keepZeros(db, item, func() error { return db.Save(item).Error })
}

// keepZeros runs store and then writes the zero values of item again. For a new row GORM
// replaces them with the column's default, so an unticked box would be stored as ticked.
func keepZeros(db *gorm.DB, item any, store func() error) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(item); err != nil {
		return err
	}
	zeros := map[string]any{}
	for _, f := range stmt.Schema.Fields {
		if _, zero := f.ValueOf(db.Statement.Context, reflect.ValueOf(item).Elem()); zero && f.DefaultValueInterface != nil {
			zeros[f.DBName] = reflect.Zero(f.FieldType).Interface()
		}
	}
	if err := store(); err != nil || len(zeros) == 0 {
		return err
	}
	return db.Model(item).UpdateColumns(zeros).Error
}
