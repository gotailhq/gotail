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

// numberParams are the limits of a number. Step is only for the arrows beside it.
type numberParams struct{ Min, Max, Step *float64 }

func f64(v float64) *float64 { return &v }

// numberInstance is a field for a number. Only its value is stored, nil for an empty one.
type numberInstance struct {
	TypeID     string       `json:"-"`
	isFraction bool         // or a whole number
	Params     numberParams `json:"-"`
	Value      any          `json:"value"`
}

func (n *numberInstance) Type() string      { return n.TypeID }
func (n *numberInstance) ScalarKey() string { return "value" }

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
	if n.isFraction {
		var f float64
		if err := json.Unmarshal(wire.Value, &f); err != nil {
			return fmt.Errorf("%s is not a number", wire.Value)
		}
		n.Value = f
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(wire.Value, &num); err != nil {
		return fmt.Errorf("%s is not a whole number", wire.Value)
	}
	i, err := num.Int64()
	if err != nil {
		return fmt.Errorf("%s is not a whole number", wire.Value)
	}
	n.Value = i
	return nil
}

// Validate asks for the limits. An empty number is fine.
func (n *numberInstance) Validate() error {
	var f float64
	switch v := n.Value.(type) {
	case int64:
		f = float64(v)
	case float64:
		f = v
	default:
		return nil
	}
	if n.Params.Min != nil && f < *n.Params.Min {
		return fmt.Errorf("the minimum is %s", strconv.FormatFloat(*n.Params.Min, 'f', -1, 64))
	}
	if n.Params.Max != nil && f > *n.Params.Max {
		return fmt.Errorf("the maximum is %s", strconv.FormatFloat(*n.Params.Max, 'f', -1, 64))
	}
	return nil
}

func (n *numberInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(n, "number")
	v.Min, v.Max, v.Step = n.Params.Min, n.Params.Max, n.Params.Step
	if v.Step == nil && !n.isFraction {
		v.Step = f64(1)
	}
	return v
}
