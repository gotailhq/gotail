package admin

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/streamfield"
)

// FieldView describes one form field for the JSON API consumed by the React
// SPA. Kind is one of: text, email, password, number, checkbox, datetime,
// textarea, stream, select, file. Stream fields additionally carry
// AllowedBlocks describing every block type the field accepts, so the SPA can
// render a proper block editor instead of raw JSON.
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
	// AllowRoot marks a page field that also accepts the top of the tree: the
	// parent of a page, where "not inside any other page" is a real answer rather
	// than a missing one.
	AllowRoot bool `json:"allow_root,omitempty"`
	// Tab is the editor tab a field belongs to — a page's Content or Promote —
	// and empty on every form that has none, which is all of them but a page's.
	// It is the framework's split, never a page type's: a type lays its own
	// fields out in panels instead (see Group).
	Tab      string   `json:"tab,omitempty"`
	Group    string   `json:"group,omitempty"`     // panel heading; consecutive fields share one
	DateMode string   `json:"date_mode,omitempty"` // time fields: date | datetime (default) | time
	MinValue *float64 `json:"min,omitempty"`       // number fields: declared bounds/step
	MaxValue *float64 `json:"max,omitempty"`
	Step     *float64 `json:"step,omitempty"`
}

// Option is one choice of a select control; Selected marks the option
// preselected.
type Option struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Selected bool   `json:"selected,omitempty"`
}

// fieldKind controls how a generic form renders and parses one field.
type fieldKind int

const (
	kindString fieldKind = iota
	kindText
	kindNumber
	kindFloat
	kindBool
	kindTime
	kindStream
	kindRichText
	kindImage
	kindDocument
	kindSnippet
)

// fieldSpec is one editable field of an object, in stable declaration order.
type fieldSpec struct {
	Name         string
	GoName       string // Go field name; Name is its JSON tag when present
	Label        string // display label: the label tag, or the humanized Go name
	HelpText     string // from the help tag; empty when unset
	Kind         fieldKind
	Value        string                  // current value rendered as a string
	Allowed      []streamfield.BlockView // stream fields: allowed block descriptions
	SnippetTable string                  // typed snippet refs: the snippet table
	Group        string                  // from the gotail tag: the panel/tab the field lives in
	Required     bool                    // gorm-style: plain string is required, *string optional
	DateMode     string                  // time fields: "date", "time" or "datetime" (default)
	MinValue     *float64                // number fields: declared min/max/step from the gotail tag
	MaxValue     *float64
	Step         *float64
}

// isRequiredField applies gorm's nullability convention to form fields: a
// field declared as plain string must carry a non-empty value; *string makes
// it optional. Other kinds (checkbox, number, time, stream, choosers) have
// natural empty states and are never required.
func isRequiredField(f reflect.StructField) bool {
	t := f.Type
	if t.Kind() == reflect.Pointer {
		return false
	}
	return t.Kind() == reflect.String
}

var skipFieldNames = map[string]bool{
	"ID": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true,
	"BasePage": true, "SEOFields": true, "Data": true,
}

// formBindOptions tunes how a submitted body is written onto a model.
type formBindOptions struct {
	// skip names the fields the caller writes itself (its own base fields), in
	// both JSON and Go spelling.
	skip map[string]bool
	// present writes only the fields the body actually carries. A form screen
	// submits every field, so the default (false) means "an absent field is
	// empty"; a partial update — the media library's inline alt-text save —
	// sets it so one field can be edited without clearing the rest.
	present bool
}

// bindFormValues copies JSON form values into a model instance, one struct field
// at a time. It is generic over models, so pages, snippets, settings, accounts,
// images and documents all bind their forms with it. Values arrive as strings
// (the SPA submits raw form values; checkboxes send "1" when checked and "" when
// unchecked); a required field — a plain string, by the gorm-style nullability
// convention — is refused when empty.
func bindFormValues(inst reflect.Value, vals map[string]string, opt formBindOptions) error {
	v := inst.Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		if opt.skip[name] || opt.skip[f.Name] {
			continue
		}
		form, carried := vals[name]
		if opt.present && !carried {
			continue
		}
		if isRequiredField(f) && form == "" {
			return fmt.Errorf("field %s is required", f.Name)
		}
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		var min, max *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, _ = numberParams(f)
		}
		if err := setFieldValue(fv, kind, form, min, max); err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
	}
	return nil
}

// objectFields extracts the editable fields of v (a concrete page or snippet
// struct) for generic form rendering. Embedded BasePage/SEOFields and
// bookkeeping fields are skipped; SEO is handled explicitly by callers.
func objectFields(v reflect.Value) []fieldSpec {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	var out []fieldSpec
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		if skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		fv := v.Field(i)
		kind, val, allowed, table := describeField(f, fv)
		label := humanize(f.Name)
		if tag := f.Tag.Get("label"); tag != "" {
			label = tag // explicit label is used verbatim
		}
		dm := ""
		if kind == kindTime {
			dm = dateMode(f)
		}
		var min, max, step *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, step = numberParams(f)
		}
		out = append(out, fieldSpec{Name: name, GoName: f.Name, Label: label, HelpText: f.Tag.Get("help"), Kind: kind, Value: val, Allowed: allowed, SnippetTable: table, Required: isRequiredField(f), DateMode: dm, MinValue: min, MaxValue: max, Step: step})
	}
	return out
}

// dateMode reads the gotail tag on a time.Time field: "date" or "time".
// Anything else — no tag, or an unrecognized value — is "datetime", so
// existing models keep their current behaviour unchanged. The mode decides
// which control the SPA renders and how the stored value is serialized.
func dateMode(f reflect.StructField) string {
	switch f.Tag.Get("gotail") {
	case "date", "time":
		return f.Tag.Get("gotail")
	default:
		return "datetime"
	}
}

// numberParams reads the numeric constraints a developer declares on a
// number field via the gotail tag: "min=0,max=5,step=0.01" — comma-separated
// key=value pairs. min/max are enforced server-side on save; step is UI-only
// (it steers the SPA's NumberField). Malformed pairs are ignored, so a tag
// carrying other information keeps working.
func numberParams(f reflect.StructField) (min, max, step *float64) {
	tag := f.Tag.Get("gotail")
	if tag == "" {
		return nil, nil, nil
	}
	for _, part := range strings.Split(tag, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		val, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64)
		if err != nil {
			continue
		}
		v := val
		switch strings.TrimSpace(kv[0]) {
		case "min":
			min = &v
		case "max":
			max = &v
		case "step":
			step = &v
		}
	}
	return min, max, step
}

// describeField determines the form kind, string value, (for stream fields)
// the allowed block descriptions, and (for typed snippet refs) the snippet
// table name.
func describeField(f reflect.StructField, fv reflect.Value) (fieldKind, string, []streamfield.BlockView, string) {
	t := f.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if ref, ok := fv.Interface().(interface {
		SnippetTable() string
		ID() uint
	}); ok {
		return kindSnippet, strconv.FormatUint(uint64(ref.ID()), 10), nil, ref.SnippetTable()
	}
	switch t {
	case reflect.TypeOf(richtext.RichText("")):
		return kindRichText, fv.String(), nil, ""
	case reflect.TypeOf(media.ImageRef(0)):
		return kindImage, strconv.FormatUint(fv.Uint(), 10), nil, ""
	case reflect.TypeOf(media.DocumentRef(0)):
		return kindDocument, strconv.FormatUint(fv.Uint(), 10), nil, ""
	}
	switch t.Kind() {
	case reflect.String:
		kind := kindString
		if tag := f.Tag.Get("gorm"); tag != "" && strings.Contains(tag, "type:text") {
			kind = kindText
		}
		sv := fv
		for sv.Kind() == reflect.Pointer {
			if sv.IsNil() {
				return kind, "", nil, "" // nil pointer renders as empty
			}
			sv = sv.Elem()
		}
		return kind, sv.String(), nil, ""
	case reflect.Bool:
		return kindBool, strconv.FormatBool(fv.Bool()), nil, ""
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return kindNumber, strconv.FormatInt(fv.Int(), 10), nil, ""
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return kindNumber, strconv.FormatUint(fv.Uint(), 10), nil, ""
	case reflect.Float32, reflect.Float64:
		return kindFloat, strconv.FormatFloat(fv.Float(), 'f', -1, 64), nil, ""
	case reflect.Struct:
		if t == reflect.TypeOf(time.Time{}) {
			// The field may be *time.Time (an optional date, like an account's
			// last sign-in), in which case a nil pointer is simply empty.
			var tv time.Time
			if fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					return kindTime, "", nil, ""
				}
				tv = fv.Elem().Interface().(time.Time)
			} else {
				tv = fv.Interface().(time.Time)
			}
			if tv.IsZero() {
				return kindTime, "", nil, ""
			}
			// Serialize in the field's declared mode so the round trip is
			// exact: a date-only field never shows its (midnight) time part,
			// and a time-only field never shows its sentinel date.
			switch dateMode(f) {
			case "date":
				return kindTime, tv.Format("2006-01-02"), nil, ""
			case "time":
				return kindTime, tv.Format("15:04"), nil, ""
			default:
				return kindTime, tv.Format("2006-01-02T15:04:05"), nil, ""
			}
		}
		if isStreamSchema(t) {
			b, err := json.Marshal(fv.Interface())
			if err != nil {
				return kindString, "", nil, ""
			}
			allowed := []streamfield.BlockView{}
			if s, ok := fv.Interface().(streamfield.DescribableSchema); ok {
				for _, blk := range s.AllowedBlocks() {
					allowed = append(allowed, streamfield.DescribeBlock(blk))
				}
			}
			return kindStream, string(b), allowed, ""
		}
		return kindString, fv.String(), nil, ""
	default:
		return kindString, fv.String(), nil, ""
	}
}

// isStreamSchema reports whether t is a streamfield.Schema[...] instance (a
// struct with an exported Items slice field).
func isStreamSchema(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	f, ok := t.FieldByName("Items")
	if !ok {
		return false
	}
	ft := f.Type
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	return ft.Kind() == reflect.Slice
}

// viewKind maps a fieldKind to the control kind used by the SPA form.
func viewKind(k fieldKind) string {
	switch k {
	case kindString:
		return "text"
	case kindText:
		return "textarea"
	case kindNumber, kindFloat:
		return "number"
	case kindBool:
		return "checkbox"
	case kindTime:
		return "datetime"
	case kindStream:
		return "stream"
	case kindRichText:
		return "rich_text"
	case kindImage:
		return "image"
	case kindDocument:
		return "document"
	case kindSnippet:
		return "snippet"
	default:
		return "text"
	}
}

// humanize turns a Go field name into a readable label ("MetaTitle" ->
// "Meta Title").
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

// fieldViewFromSpec converts a reflection-derived fieldSpec into the view
// model consumed by the SPA.
func fieldViewFromSpec(f fieldSpec) FieldView {
	fv := FieldView{Name: f.Name, Label: f.Label, HelpText: f.HelpText, Kind: viewKind(f.Kind), Value: f.Value, AllowedBlocks: f.Allowed, SnippetTable: f.SnippetTable, Group: f.Group, Required: f.Required, DateMode: f.DateMode, MinValue: f.MinValue, MaxValue: f.MaxValue, Step: f.Step}
	if f.Kind == kindBool {
		fv.Checked = f.Value == "true" || f.Value == "1"
	}
	return fv
}

// setFieldValue parses a form value into the field according to its kind.
// Values arrive as strings (the SPA submits raw form values; checkboxes send
// "1" when checked and "" when unchecked). min/max are the bounds declared on
// the field's gotail tag (nil when undeclared) and are enforced here, so a
// value outside the developer's range is rejected before it is stored.
func setFieldValue(fv reflect.Value, kind fieldKind, form string, min, max *float64) error {
	t := fv.Type()
	for t.Kind() == reflect.Pointer {
		if fv.IsNil() {
			fv.Set(reflect.New(t.Elem()))
		}
		fv = fv.Elem()
		t = fv.Type()
	}
	switch kind {
	case kindString, kindText, kindRichText:
		fv.SetString(form)
	case kindBool:
		fv.SetBool(form == "1" || form == "true")
	case kindNumber:
		if form == "" {
			fv.Set(reflect.Zero(t)) // an emptied field stores no number
			return nil
		}
		n, err := strconv.ParseInt(form, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid number %q", form)
		}
		if min != nil && float64(n) < *min {
			return fmt.Errorf("value below minimum %g", *min)
		}
		if max != nil && float64(n) > *max {
			return fmt.Errorf("value above maximum %g", *max)
		}
		switch t.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fv.SetInt(n)
		default:
			if n < 0 {
				return fmt.Errorf("negative value for unsigned field")
			}
			fv.SetUint(uint64(n))
		}
	case kindFloat:
		if form == "" {
			fv.Set(reflect.Zero(t)) // an emptied field stores no number
			return nil
		}
		n, err := strconv.ParseFloat(form, 64)
		if err != nil {
			return fmt.Errorf("invalid number %q", form)
		}
		if min != nil && n < *min {
			return fmt.Errorf("value below minimum %g", *min)
		}
		if max != nil && n > *max {
			return fmt.Errorf("value above maximum %g", *max)
		}
		fv.SetFloat(n)
	case kindImage, kindDocument, kindSnippet:
		if form == "" {
			fv.Set(reflect.Zero(t)) // cleared: the field stores no reference
			return nil
		}
		n, err := strconv.ParseUint(form, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid id %q", form)
		}
		fv.SetUint(n)
	case kindTime:
		if form == "" {
			fv.Set(reflect.Zero(t)) // an emptied field stores no time
			return nil
		}
		// The SPA date controls submit one of three shapes, and the shape is
		// what carries the editor's chosen mode: a bare date (midnight), a
		// full timestamp, or a bare time. A bare time has no date to live in,
		// so it is stored against a fixed sentinel date (year 1) that the
		// serializer and list views recognise as "time only".
		for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
			tv, err := time.Parse(layout, form)
			if err == nil {
				fv.Set(reflect.ValueOf(tv))
				return nil
			}
		}
		if tv, err := time.Parse("2006-01-02", form); err == nil {
			fv.Set(reflect.ValueOf(tv))
			return nil
		}
		for _, layout := range []string{"15:04:05", "15:04"} {
			tv, err := time.Parse(layout, form)
			if err == nil {
				fv.Set(reflect.ValueOf(time.Date(1, 1, 1, tv.Hour(), tv.Minute(), tv.Second(), 0, time.UTC)))
				return nil
			}
		}
		return fmt.Errorf("invalid time %q", form)
	case kindStream:
		if form == "" {
			return nil // leave empty stream
		}
		if err := json.Unmarshal([]byte(form), fv.Addr().Interface()); err != nil {
			return fmt.Errorf("invalid stream JSON: %w", err)
		}
		// Validate the whole edited stream (allowed types, per-block rules,
		// min/max counts) before persisting.
		if s, ok := fv.Interface().(streamfield.ValidatableSchema); ok {
			return s.Validate()
		}
	default:
		return fmt.Errorf("unknown field kind")
	}
	return nil
}

// modelExtraFields returns the fields a project's own model adds to one of the
// framework's screens (accounts, images, documents), in declaration order. The
// model embeds the framework's struct, and objectFields skips anonymous fields,
// so only the project's own fields come back; names the screen's base form
// already owns are left to it, so nothing is offered twice.
func modelExtraFields(model any, reserved map[string]bool) []FieldView {
	var out []FieldView
	for _, f := range objectFields(reflect.ValueOf(model)) {
		if reserved[f.Name] || reserved[f.GoName] {
			continue
		}
		out = append(out, fieldViewFromSpec(f))
	}
	return out
}

// applyModelFields writes a project's own model fields from a submitted body,
// leaving the base fields to the handler that owns them.
func applyModelFields(model any, vals map[string]string, reserved map[string]bool) error {
	return bindFormValues(reflect.ValueOf(model), vals, formBindOptions{skip: reserved})
}

// assignDefault writes one validated default value onto a field. It is only
// called after checkDefaults has proven the value fits the field's type, so
// the conversion cannot fail.
func assignDefault(fv reflect.Value, val any) {
	t := fv.Type()
	for t.Kind() == reflect.Pointer {
		if fv.IsNil() {
			fv.Set(reflect.New(t.Elem()))
		}
		fv = fv.Elem()
		t = fv.Type()
	}
	dv := reflect.ValueOf(val)
	if dv.Type() != t {
		dv = dv.Convert(t) // fits by construction (validated at registration)
	}
	fv.Set(dv)
}

// applyDefaults writes new-form defaults onto a fresh instance. Keys are form
// field names (the json tag); values were validated at registration, so this
// cannot fail.
func applyDefaults(defaults map[string]any, inst reflect.Value) {
	if len(defaults) == 0 {
		return
	}
	v := inst.Elem()
	for name, val := range defaults {
		if val == nil {
			continue
		}
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
				continue
			}
			if f.Name == name {
				assignDefault(v.Field(i), val)
				break
			}
			if tag := f.Tag.Get("json"); tag != "" && tag != "-" && tag == name {
				assignDefault(v.Field(i), val)
				break
			}
		}
	}
}
