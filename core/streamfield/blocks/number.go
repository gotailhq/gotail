package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"strconv"

	"github.com/a-h/templ"

	"github.com/gotailhq/gotail/core/streamfield"
)

// NumberParams declares the numeric range of a number block: min/max are
// enforced server-side at validation time, and step steers the SPA's stepper
// (UI-only). All three are optional; undeclared means unbounded.
type NumberParams struct {
	Min  *float64 `json:"min,omitempty"`
	Max  *float64 `json:"max,omitempty"`
	Step *float64 `json:"step,omitempty"`
}

// F64 returns a pointer to v for NumberParams fields, so declared bounds can
// be written inline: NumberParams{Min: F64(0), Max: F64(5)}.
func F64(v float64) *float64 { return &v }

// numberKind selects the storage shape of a configurable number block:
// integer, binary float or exact decimal string.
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

// numberInstance is a configurable number block: the block-level equivalent
// of a model field's gotail:"min=0,max=5,step=0.01" tag. The declared params
// are captured by the registration factory (like choice/struct blocks) and
// are never serialized into stored values — only the value is.
type numberInstance struct {
	TypeID string       `json:"-"`
	kind   numberKind   `json:"-"`
	Params NumberParams `json:"-"`
	Value  any          `json:"value"`
}

func (n *numberInstance) Type() string        { return n.TypeID }
func (n *numberInstance) DefaultKey() string  { return "value" }
func (n *numberInstance) Meta() streamfield.BlockMeta {
	m := numberMeta[n.kind]
	return streamfield.BlockMeta{Label: humanize(n.TypeID), Icon: m.icon, Description: m.desc, Category: "Field"}
}

// UnmarshalJSON parses the stored value per kind. A missing or null value
// becomes the kind's zero shape (0 / 0.0 / ""), matching the built-in blocks.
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
			return fmt.Errorf("invalid integer %q", string(wire.Value))
		}
		i, err := num.Int64()
		if err != nil {
			return fmt.Errorf("invalid integer %q", string(wire.Value))
		}
		n.Value = i
	case NumberFloat:
		var f float64
		if err := json.Unmarshal(wire.Value, &f); err != nil {
			return fmt.Errorf("invalid number %q", string(wire.Value))
		}
		n.Value = f
	case NumberDecimal:
		var s string
		if err := json.Unmarshal(wire.Value, &s); err != nil {
			return fmt.Errorf("invalid decimal %q", string(wire.Value))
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

// Validate enforces the declared bounds (same messages as model-field
// number params) plus the decimal shape rule for exact decimals.
func (n *numberInstance) Validate() error {
	if n.kind == NumberDecimal {
		s, _ := n.Value.(string)
		if s != "" && !decimalRe.MatchString(s) {
			return fmt.Errorf("invalid decimal number %q", s)
		}
	}
	f, ok := n.numericValue()
	if !ok {
		return fmt.Errorf("invalid number %v", n.Value)
	}
	if n.Params.Min != nil && f < *n.Params.Min {
		return fmt.Errorf("value below minimum %g", *n.Params.Min)
	}
	if n.Params.Max != nil && f > *n.Params.Max {
		return fmt.Errorf("value above maximum %g", *n.Params.Max)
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

func (n *numberInstance) AdminForm() templ.Component {
	step := "any"
	if n.Params.Step != nil {
		step = strconv.FormatFloat(*n.Params.Step, 'f', -1, 64)
	}
	return formFragment(fmt.Sprintf(`<div class="block-form"><label>Value <input type="number" step="%s" name="value"></label></div>`, step))
}

// Describe exposes the declared params to the admin UI: the SPA renders a
// NumberField with steppers and min/max/step, exactly like model number fields.
func (n *numberInstance) Describe() streamfield.BlockView {
	v := metaView(n, "number")
	v.Min = n.Params.Min
	v.Max = n.Params.Max
	v.Step = n.Params.Step
	return v
}

// RegisterNumberBlock registers a number block with declared bounds under
// typeID: the block-level equivalent of a model field's
// gotail:"min=0,max=5,step=0.01" tag. kind picks the storage shape
// (int/float/decimal), params the declared range; step is UI-only and
// min/max are enforced server-side on every save.
func RegisterNumberBlock(typeID string, kind numberKind, p NumberParams) streamfield.Block {
	inst := &numberInstance{TypeID: typeID, kind: kind, Params: p}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &numberInstance{TypeID: typeID, kind: kind, Params: p}
	})
	return inst
}
