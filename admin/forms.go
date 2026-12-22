package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/internal/formfield"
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
	// AllowRoot lets a page field take the top of the tree as its value.
	AllowRoot bool `json:"allow_root,omitempty"`
	// Tab is the page editor's tab, Content or Promote. Other forms leave it empty.
	Tab      string   `json:"tab,omitempty"`
	Group    string   `json:"group,omitempty"`     // panel heading; consecutive fields share one
	DateMode string   `json:"date_mode,omitempty"` // time fields: date | datetime (default) | time
	MinValue *float64 `json:"min,omitempty"`       // number fields: declared bounds/step
	MaxValue *float64 `json:"max,omitempty"`
	Step     *float64 `json:"step,omitempty"`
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

// modelFields returns the editable fields of v with their values.
func modelFields(v reflect.Value) []modelField {
	v = reflect.Indirect(v)
	fields := formfield.Of(v.Type())
	out := make([]modelField, 0, len(fields))
	for _, f := range fields {
		fv := FieldView{
			Name:     formfield.Name(f),
			Label:    fieldLabel(f),
			HelpText: f.Tag.Get("help"),
			Kind:     controlOf(f),
			Value:    valueText(f, v.FieldByIndex(f.Index)),
			Required: formfield.Required(f),
		}
		zero := reflect.Zero(baseType(f.Type)).Interface()
		switch fv.Kind {
		case kindCheckbox:
			fv.Checked = fv.Value == "true"
		case kindNumber:
			fv.MinValue, fv.MaxValue, fv.Step = numberParams(f)
			if k := baseType(f.Type).Kind(); fv.Step == nil && k != reflect.Float32 && k != reflect.Float64 {
				fv.Step = new(1.0)
			}
		case kindTime:
			fv.DateMode = dateMode(f)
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

func fieldLabel(f reflect.StructField) string {
	if label := f.Tag.Get("label"); label != "" {
		return label
	}
	return humanize(f.Name)
}

// humanize turns a Go field name into a label: "MetaTitle" becomes "Meta Title".
func humanize(s string) string {
	var out strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func baseType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// controlOf picks the control that edits a field.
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
		return strconv.FormatUint(uint64(x.ID()), 10)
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

// setValue parses text into v, the value of field f. Its errors complete a sentence that
// starts with the field's label.
func setValue(f reflect.StructField, v reflect.Value, text string) error {
	kind := controlOf(f)
	if kind == kindStream && text == "" || kind == kindTime && text == valueText(f, v) {
		return nil // nothing sent, or a time as it was, of which the form hides the fractions
	}
	if v.Kind() == reflect.Pointer {
		if text == "" && kind != kindCheckbox {
			v.SetZero()
			return nil
		}
		target := reflect.New(f.Type.Elem())
		if err := parseValue(f, kind, target.Elem(), text); err != nil {
			return err
		}
		v.Set(target)
		return nil
	}
	return parseValue(f, kind, v, text)
}

func parseValue(f reflect.StructField, kind string, v reflect.Value, text string) error {
	switch {
	case kind == kindTime:
		return parseTime(dateMode(f), v, text)
	case kind == kindStream:
		stream := reflect.New(v.Type())
		if err := json.Unmarshal([]byte(withoutNUL.Replace(text)), stream.Interface()); err != nil {
			return fmt.Errorf("is not valid: %w", err)
		}
		if s, ok := stream.Interface().(streamfield.ValidatableSchema); ok {
			if err := s.Validate(); err != nil {
				return fmt.Errorf("is not valid: %w", err)
			}
		}
		v.Set(stream.Elem())
	case v.Kind() == reflect.String:
		if limit := maxLength(f); limit > 0 && utf8.RuneCountInString(text) > limit {
			return fmt.Errorf("must be at most %d characters", limit)
		}
		v.SetString(text)
	case v.Kind() == reflect.Bool:
		v.SetBool(text == "1" || text == "true")
	default:
		return parseNumber(f, v, strings.TrimSpace(text))
	}
	return nil
}

var charColumn = regexp.MustCompile(`(?i)char[a-z ]*\((\d+)\)`)

// maxLength is how long the gorm tag of a field lets its text be, or 0. SQLite would not mind.
func maxLength(f reflect.StructField) int {
	tag := schema.ParseTagSetting(f.Tag.Get("gorm"), ";")
	size := tag["SIZE"]
	if column, ok := tag["TYPE"]; ok {
		size = ""
		if found := charColumn.FindStringSubmatch(column); found != nil {
			size = found[1]
		}
	}
	n, _ := strconv.Atoi(size)
	return n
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
	low, high := numberRange(v)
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

// numberRange is what fits in v.
func numberRange(v reflect.Value) (low, high float64) {
	bits := v.Type().Bits()
	switch {
	case v.CanInt():
		return -math.Ldexp(1, bits-1), math.Ldexp(1, bits-1) - 1
	case v.CanUint():
		return 0, math.Ldexp(1, min(bits, 63)) - 1
	case bits == 32:
		return -math.MaxFloat32, math.MaxFloat32
	}
	return -math.MaxFloat64, math.MaxFloat64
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

// fieldError tells the user why a value was refused, and the form which field to blame.
type fieldError struct{ field, reason string }

func (e *fieldError) Error() string { return e.reason }

// setFields copies submitted values into inst, except for the names in reserved. A field
// that was not sent keeps its value, because its form may hide it.
func setFields(inst reflect.Value, vals map[string]string, reserved map[string]bool) error {
	v := reflect.Indirect(inst)
	for _, f := range formfield.Of(v.Type()) {
		name := formfield.Name(f)
		text, sent := vals[name]
		if !sent || reserved[name] || reserved[f.Name] {
			continue
		}
		if err := setValue(f, v.FieldByIndex(f.Index), text); err != nil {
			return &fieldError{name, fmt.Sprintf("%s %v.", fieldLabel(f), err)}
		}
	}
	return nil
}

// bindForm is setFields for a whole form: it also refuses an empty required field. With
// partial set, one that was not sent may stay empty.
func bindForm(inst reflect.Value, vals map[string]string, reserved map[string]bool, partial bool) error {
	if err := setFields(inst, vals, reserved); err != nil {
		return err
	}
	v := reflect.Indirect(inst)
	for _, f := range formfield.Of(v.Type()) {
		name := formfield.Name(f)
		if reserved[name] || reserved[f.Name] || !formfield.Required(f) {
			continue
		}
		if _, sent := vals[name]; (sent || !partial) && v.FieldByIndex(f.Index).IsZero() {
			return &fieldError{name, fieldLabel(f) + " is required."}
		}
	}
	return nil
}

// modelExtraFields returns the fields a project's own model adds to a form of the
// framework. The names in reserved belong to that form.
func modelExtraFields(model any, reserved map[string]bool) []FieldView {
	out := []FieldView{}
	for _, f := range modelFields(reflect.ValueOf(model)) {
		if !reserved[f.Name] && !reserved[f.GoName] {
			out = append(out, f.FieldView)
		}
	}
	return out
}

// saveForm stores a model that was filled from a form.
func (s *Server) saveForm(ctx context.Context, item any) error {
	return s.keepZeros(ctx, item, func() error { return s.db.WithContext(ctx).Save(item).Error })
}

// keepZeros runs store and then writes the zero values of item again. For a new row GORM
// replaces them with the column's default, so an unticked box would be stored as ticked.
func (s *Server) keepZeros(ctx context.Context, item any, store func() error) error {
	stmt := &gorm.Statement{DB: s.db}
	if err := stmt.Parse(item); err != nil {
		return err
	}
	zeros := map[string]any{}
	for _, f := range stmt.Schema.Fields {
		if _, zero := f.ValueOf(ctx, reflect.ValueOf(item).Elem()); zero && f.DefaultValueInterface != nil {
			zeros[f.DBName] = reflect.Zero(f.FieldType).Interface()
		}
	}
	if err := store(); err != nil || len(zeros) == 0 {
		return err
	}
	return s.db.WithContext(ctx).Model(item).UpdateColumns(zeros).Error
}
