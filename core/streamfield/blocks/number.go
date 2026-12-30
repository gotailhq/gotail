package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strconv"

	"gotail.org/core/streamfield"
)

// IntegerBlock is a whole number. Its value is nil when nobody has filled it in.
type IntegerBlock struct {
	Value *int64 `json:"value"`
}

func (b IntegerBlock) Type() string      { return "integer" }
func (b IntegerBlock) ScalarKey() string { return "value" }

func (b IntegerBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Number", Icon: "hash", Description: "A whole number", Category: "Values"}
}

func (b IntegerBlock) Validate() error { return nil }

func (b IntegerBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if b.Value == nil {
		return "", nil
	}
	return template.HTML(strconv.FormatInt(*b.Value, 10)), nil
}

// TemplateData is a number in any case, so that a template can compare it.
func (b IntegerBlock) TemplateData(context.Context) (any, error) {
	if b.Value == nil {
		return int64(0), nil
	}
	return *b.Value, nil
}

func (b IntegerBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "number")
}

// FloatBlock is a number. Its value is nil when nobody has filled it in.
type FloatBlock struct {
	Value *float64 `json:"value"`
}

func (b FloatBlock) Type() string      { return "float" }
func (b FloatBlock) ScalarKey() string { return "value" }

func (b FloatBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Decimal number", Icon: "sigma", Description: "Such as 2.5", Category: "Values"}
}

func (b FloatBlock) Validate() error { return nil }

func (b FloatBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if b.Value == nil {
		return "", nil
	}
	return template.HTML(strconv.FormatFloat(*b.Value, 'f', -1, 64)), nil
}

func (b FloatBlock) TemplateData(context.Context) (any, error) {
	if b.Value == nil {
		return float64(0), nil
	}
	return *b.Value, nil
}

func (b FloatBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "number")
}

// DecimalBlock is an exact decimal number, held as a string to avoid float rounding.
type DecimalBlock struct {
	Value string `json:"value"`
}

// UnmarshalJSON takes the value as a string or as a number.
func (b *DecimalBlock) UnmarshalJSON(data []byte) error {
	var wire struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	v, err := decimalFromJSON(wire.Value)
	if err != nil {
		return err
	}
	b.Value = v
	return nil
}

func (b DecimalBlock) Type() string      { return "decimal" }
func (b DecimalBlock) ScalarKey() string { return "value" }
func (b DecimalBlock) String() string    { return b.Value }

func (b DecimalBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Exact number", Icon: "circle-dot", Description: "Keeps every digit, such as a price", Category: "Values"}
}

func (b DecimalBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !decimalRe.MatchString(b.Value) {
		return fmt.Errorf("“%s” is not a number", b.Value)
	}
	return nil
}

func (b DecimalBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b DecimalBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b DecimalBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "decimal")
}

var decimalRe = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// decimalFromJSON reads a decimal from a JSON string or from the JSON number the
// admin submits. A number keeps its digits as written, without float rounding.
func decimalFromJSON(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return "", fmt.Errorf("%s is not a number", raw)
	}
	return n.String(), nil
}

// NumberParams is the optional range of a number block. Min and Max are validated;
// Step only sets the stepper in the admin.
type NumberParams struct {
	Min  *float64 `json:"min,omitempty"`
	Max  *float64 `json:"max,omitempty"`
	Step *float64 `json:"step,omitempty"`
}

// F64 returns a pointer to v, for use in NumberParams{Min: F64(0), Max: F64(5)}.
func F64(v float64) *float64 { return &v }

// numberKind selects how a number block reads its value.
type numberKind int

const (
	NumberInt numberKind = iota
	NumberFloat
	NumberDecimal
)

var numberMeta = map[numberKind]struct {
	icon string
	desc string
}{
	NumberInt:     {"hash", "A whole number"},
	NumberFloat:   {"sigma", "Such as 2.5"},
	NumberDecimal: {"circle-dot", "Keeps every digit, such as a price"},
}

func (n *numberInstance) TemplateData(context.Context) (any, error) {
	if n.Value == nil {
		return zeroNumberValue(n.kind), nil
	}
	return n.Value, nil
}

// numberInstance is a registered number block. Only its value is stored, nil for an empty one.
type numberInstance struct {
	TypeID string       `json:"-"`
	kind   numberKind   `json:"-"`
	Params NumberParams `json:"-"`
	Value  any          `json:"value"`
}

func (n *numberInstance) Type() string      { return n.TypeID }
func (n *numberInstance) ScalarKey() string { return "value" }

func (n *numberInstance) Meta() streamfield.BlockMeta {
	m := numberMeta[n.kind]
	return streamfield.BlockMeta{Label: humanize(n.TypeID), Icon: m.icon, Description: m.desc, Category: "Values"}
}

// UnmarshalJSON parses the value for its kind.
func (n *numberInstance) UnmarshalJSON(data []byte) error {
	var wire struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	n.Value = nil
	if len(wire.Value) == 0 || string(wire.Value) == "null" {
		return nil
	}
	switch n.kind {
	case NumberInt:
		var num json.Number
		if err := json.Unmarshal(wire.Value, &num); err != nil {
			return fmt.Errorf("%s is not a whole number", wire.Value)
		}
		i, err := num.Int64()
		if err != nil {
			return fmt.Errorf("%s is not a whole number", wire.Value)
		}
		n.Value = i
	case NumberFloat:
		var f float64
		if err := json.Unmarshal(wire.Value, &f); err != nil {
			return fmt.Errorf("%s is not a number", wire.Value)
		}
		n.Value = f
	case NumberDecimal:
		s, err := decimalFromJSON(wire.Value)
		if err != nil {
			return err
		}
		n.Value = s
	}
	return nil
}

// numericValue converts the stored value to a float for bounds checking.
func (n *numberInstance) numericValue() (float64, bool) {
	switch v := n.Value.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

// Validate enforces the declared bounds and the format of a decimal. An empty number is fine.
func (n *numberInstance) Validate() error {
	if n.Value == nil || n.Value == "" {
		return nil
	}
	if n.kind == NumberDecimal {
		s, _ := n.Value.(string)
		if !decimalRe.MatchString(s) {
			return fmt.Errorf("“%s” is not a number", s)
		}
	}
	f, ok := n.numericValue()
	if !ok {
		return fmt.Errorf("%v is not a number", n.Value)
	}
	if n.Params.Min != nil && f < *n.Params.Min {
		return fmt.Errorf("the minimum is %s", strconv.FormatFloat(*n.Params.Min, 'f', -1, 64))
	}
	if n.Params.Max != nil && f > *n.Params.Max {
		return fmt.Errorf("the maximum is %s", strconv.FormatFloat(*n.Params.Max, 'f', -1, 64))
	}
	return nil
}

func (n *numberInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	switch v := n.Value.(type) {
	case int64:
		return template.HTML(strconv.FormatInt(v, 10)), nil
	case float64:
		return template.HTML(strconv.FormatFloat(v, 'f', -1, 64)), nil
	default:
		s, _ := n.Value.(string)
		return template.HTML(html.EscapeString(s)), nil
	}
}

func (n *numberInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(n, "number")
	if n.kind == NumberDecimal {
		v.Kind = "decimal"
	}
	v.Min = n.Params.Min
	v.Max = n.Params.Max
	v.Step = n.Params.Step
	if v.Step == nil && n.kind == NumberInt {
		v.Step = F64(1)
	}
	return v
}

func zeroNumberValue(k numberKind) any {
	switch k {
	case NumberInt:
		return int64(0)
	case NumberFloat:
		return float64(0)
	default:
		return ""
	}
}

// RegisterNumberBlock registers a number block with declared bounds, like a model
// field's gotail:"min=0,max=5,step=0.01" tag.
func RegisterNumberBlock(typeID string, kind numberKind, p NumberParams) streamfield.Block {
	return streamfield.RegisterBlock(&numberInstance{TypeID: typeID, kind: kind, Params: p})
}
