package admin

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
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
