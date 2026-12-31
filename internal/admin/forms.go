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
	Of            string                  `json:"of,omitempty"`            // a list: "image", "document", "page" or "snippet"
	TagBy         string                  `json:"tag_by,omitempty"`        // a list of snippets: the field of theirs in which one types them
	SnippetTable  string                  `json:"snippet_table,omitempty"` // typed snippet refs
	PageTypes     []string                `json:"page_types,omitempty"`    // typed page refs, empty for any type
	LiveOnly      bool                    `json:"live_only,omitempty"`     // pages: only those that are online
	Formats       []string                `json:"formats,omitempty"`       // images and documents: only these, such as "jpeg"
	// IsParent marks the page field that says where a page goes, which may be the top level.
	IsParent bool `json:"is_parent,omitempty"`
	// Tab is the page editor's tab, Content or Promote. Other forms leave it empty.
	Tab      string   `json:"tab,omitempty"`
	Group    string   `json:"group,omitempty"`     // panel heading; consecutive fields share one
	DateMode string   `json:"date_mode,omitempty"` // time fields: date | datetime (default) | time
	MinValue *float64 `json:"min,omitempty"`       // number fields: declared bounds/step; lists: how many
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
	kindPage     = "page"
	kindSelect   = "select"
	kindChoices  = "multi_choice"
	kindList     = "list"
)

// snippetRef is implemented by every snippet.Ref.
type snippetRef interface {
	SnippetTable() string
	ID() uint
}

// pageRef is implemented by every page.Ref.
type pageRef interface {
	PageTypes() []string
	ID() uint
}

// modelField is a form field of a model, which panels may also name by its Go name.
type modelField struct {
	FieldView
	GoName          string
	inNew, inStored bool // see formfield.Writes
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
		case kindList:
			fv.Of = kindOfRef(f.Type.Elem())
			fv.describeRefs(f, fv.Of)
			fv.MinValue, fv.MaxValue, _ = formfield.Limits(f)
			if by, ok := formfield.TagBy(f); ok {
				fv.TagBy = formfield.Name(by)
			}
		case kindText, kindTextarea:
			fv.MaxLength = columnOf(f).size
		case kindCheckbox:
			fv.Checked = fv.Value == "true"
		case kindNumber:
			fv.MinValue, fv.MaxValue, fv.Step = formfield.Limits(f)
			if k := baseType(f.Type).Kind(); fv.Step == nil && k != reflect.Float32 && k != reflect.Float64 {
				fv.Step = new(1.0)
			}
		case kindTime:
			fv.DateMode = formfield.DateMode(f.Tag)
		case kindRichText:
			fv.Features = formfield.Features(f)
		case kindImage, kindDocument, kindSnippet, kindPage:
			fv.describeRefs(f, fv.Kind)
		case kindSelect:
			fv.Options = optionsOf(f, fv.Value, fv.Required)
		case kindChoices:
			fv.MinValue, fv.MaxValue, _ = formfield.Limits(f)
			for _, c := range formfield.ChoicesOf(f.Type.Elem()) {
				fv.Options = append(fv.Options, Option{Value: c.Value, Label: c.Label})
			}
		case kindStream:
			fv.AllowedBlocks = []streamfield.BlockView{}
			for _, b := range zero.(streamfield.DescribableSchema).AllowedBlocks() {
				fv.AllowedBlocks = append(fv.AllowedBlocks, streamfield.DescribeBlock(b))
			}
		}
		inNew, inStored := formfield.Writes(f)
		if inNew || inStored {
			out = append(out, modelField{fv, f.Name, inNew, inStored})
		}
	}
	return out
}

// describeRefs says what can be chosen for f, a reference of this kind or a list of them.
func (fv *FieldView) describeRefs(f reflect.StructField, kind string) {
	switch ref := reflect.Zero(formfield.One(f.Type)).Interface().(type) {
	case snippetRef:
		fv.SnippetTable = ref.SnippetTable()
	case pageRef:
		fv.PageTypes, fv.LiveOnly = ref.PageTypes(), true
	default:
		fv.Formats = formfield.Formats(f.Tag)
		if fv.Formats == nil && kind == kindImage {
			fv.Formats = formfield.Photos
		}
	}
}

func baseType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// optionsOf are the choices of a field. A value that is no choice any more stays one for this form, or it would look as if there were none.
func optionsOf(f reflect.StructField, value string, isRequired bool) (options []Option) {
	if !isRequired {
		options = append(options, Option{Label: "None", Selected: value == ""})
	}
	isThere := value == ""
	for _, c := range formfield.Choices(f) {
		isThere = isThere || c.Value == value
		options = append(options, Option{Value: c.Value, Label: c.Label, Selected: c.Value == value})
	}
	if !isThere {
		options = append(options, Option{Value: value, Label: value, Selected: true})
	}
	return options
}

func controlOf(f reflect.StructField) string {
	t := baseType(f.Type)
	if kind := kindOfRef(t); kind != "" {
		return kind
	}
	switch {
	case len(formfield.Choices(f)) > 0:
		return kindSelect
	case formfield.IsList(t) && formfield.IsRef(t.Elem()):
		return kindList
	case formfield.IsList(t):
		return kindChoices
	case t == reflect.TypeFor[richtext.RichText]():
		return kindRichText
	case t == reflect.TypeFor[time.Time]():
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

// kindOfRef is the control for a reference, or "" when t is none.
func kindOfRef(t reflect.Type) string {
	switch reflect.Zero(t).Interface().(type) {
	case snippetRef:
		return kindSnippet
	case pageRef:
		return kindPage
	case media.ImageRef:
		return kindImage
	case media.DocumentRef:
		return kindDocument
	}
	return ""
}

// valueText is a field's value the way its control sends it back.
func valueText(f reflect.StructField, v reflect.Value) string {
	if kind := controlOf(f); (kind == kindNumber || kind == kindSelect) && formfield.Missing(f, v) {
		return ""
	}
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
	case pageRef:
		return fmt.Sprint(x.ID())
	case time.Time:
		if x.IsZero() {
			return ""
		}
		mode := formfield.DateMode(f.Tag)
		if mode == "datetime" {
			x = x.Local()
		}
		return x.Format(formfield.TimeLayouts[mode][0])
	}
	switch { // by the kind: a type of the project may have a String method, such as one that says "open" for 1
	case formfield.IsList(v.Type()):
		return formfield.ListText(v)
	case v.Kind() == reflect.String:
		return v.String()
	case v.Kind() == reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case v.CanInt():
		return strconv.FormatInt(v.Int(), 10)
	case v.CanUint():
		return strconv.FormatUint(v.Uint(), 10)
	case v.CanFloat():
		return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits())
	case v.Kind() == reflect.Struct:
		stream := reflect.New(v.Type())
		stream.Elem().Set(v)
		return string(knownBlocks(stream))
	}
	return fmt.Sprint(v.Interface())
}

// knownBlocks is the JSON of a stored StreamField without the blocks that the program does not know any more. Editors do not
// see them, and the next save removes them.
func knownBlocks(stream reflect.Value) []byte {
	if s, ok := stream.Interface().(interface{ KeepKnown() }); ok {
		s.KeepKnown()
	}
	b, _ := json.Marshal(stream.Interface())
	return b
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
