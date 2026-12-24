package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"strconv"

	"github.com/gotailhq/gotail/core/streamfield"
)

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
	NumberInt:     {"hash", "Whole number"},
	NumberFloat:   {"sigma", "Decimal number (binary precision)"},
	NumberDecimal: {"circle-dot", "Exact decimal number"},
}

// numberInstance is a registered number block. Only its value is stored.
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
	return streamfield.BlockMeta{Label: humanize(n.TypeID), Icon: m.icon, Description: m.desc, Category: "Field"}
}

// UnmarshalJSON parses the value for its kind. A null becomes the kind's zero value.
func (n *numberInstance) UnmarshalJSON(data []byte) error {
	var wire struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	n.Value = zeroNumberValue(n.kind)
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

// numericValue converts the stored value to a float for bounds checking.
func (n *numberInstance) numericValue() (float64, bool) {
	switch v := n.Value.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case string:
		if v == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

// Validate enforces the declared bounds and the format of a decimal.
func (n *numberInstance) Validate() error {
	if n.kind == NumberDecimal {
		s, _ := n.Value.(string)
		if s != "" && !decimalRe.MatchString(s) {
			return fmt.Errorf("“%s” is not a number", s)
		}
	}
	f, ok := n.numericValue()
	if !ok {
		return fmt.Errorf("%v is not a number", n.Value)
	}
	if n.Params.Min != nil && f < *n.Params.Min {
		return fmt.Errorf("the minimum is %g", *n.Params.Min)
	}
	if n.Params.Max != nil && f > *n.Params.Max {
		return fmt.Errorf("the maximum is %g", *n.Params.Max)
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
	v := metaView(n, "number")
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

// RegisterNumberBlock registers a number block with declared bounds, like a model
// field's gotail:"min=0,max=5,step=0.01" tag.
func RegisterNumberBlock(typeID string, kind numberKind, p NumberParams) streamfield.Block {
	inst := &numberInstance{TypeID: typeID, kind: kind, Params: p}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &numberInstance{TypeID: typeID, kind: kind, Params: p}
	})
	return inst
}
