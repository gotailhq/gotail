package blocks

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"slices"
	"strings"

	"gotail.org/core/streamfield"
)

type BooleanBlock struct {
	Value bool `json:"value"`
}

func (b BooleanBlock) Type() string      { return "boolean" }
func (b BooleanBlock) ScalarKey() string { return "value" }

func (b BooleanBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Yes or no", Icon: "toggle-right", Description: "A switch", Category: "Values"}
}

func (b BooleanBlock) Validate() error { return nil }

func (b BooleanBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if b.Value {
		return template.HTML("true"), nil
	}
	return template.HTML("false"), nil
}

func (b BooleanBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b BooleanBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "checkbox")
}

type ChoiceOption = streamfield.BlockOption

func labels(options []ChoiceOption) string {
	all := make([]string, len(options))
	for i, o := range options {
		all[i] = o.Label
	}
	return strings.Join(all, ", ")
}

type choiceInstance struct {
	TypeID  string         `json:"-"`
	Options []ChoiceOption `json:"-"`
	Value   string         `json:"value"`
}

func (c *choiceInstance) Type() string      { return c.TypeID }
func (c *choiceInstance) ScalarKey() string { return "value" }

func (c *choiceInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "list", Description: labels(c.Options), Category: "Values"}
}

func (c *choiceInstance) Validate() error {
	if c.Value == "" {
		return nil
	}
	if !slices.ContainsFunc(c.Options, func(o ChoiceOption) bool { return o.Value == c.Value }) {
		return fmt.Errorf("“%s” is not one of the choices", c.Value)
	}
	return nil
}

func (c *choiceInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(c.chosen(c.Value).Label)), nil
}

func (c *choiceInstance) TemplateData(context.Context) (any, error) {
	return c.chosen(c.Value), nil
}

func (c *choiceInstance) chosen(value string) ChoiceOption {
	for _, o := range c.Options {
		if o.Value == value {
			return o
		}
	}
	return ChoiceOption{}
}

func (c *choiceInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "choice")
	v.Options = c.Options
	return v
}

// RegisterChoiceBlock registers a single choice block with the given options.
func RegisterChoiceBlock(typeID string, options ...ChoiceOption) streamfield.Block {
	return streamfield.RegisterBlock(&choiceInstance{TypeID: typeID, Options: options})
}

type multiChoiceInstance struct {
	TypeID  string         `json:"-"`
	Options []ChoiceOption `json:"-"`
	Values  []string       `json:"values"`
}

func (c *multiChoiceInstance) Type() string      { return c.TypeID }
func (c *multiChoiceInstance) ScalarKey() string { return "values" }

func (c *multiChoiceInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "list-checks", Description: labels(c.Options), Category: "Values"}
}

func (c *multiChoiceInstance) Validate() error {
	allowed := map[string]bool{}
	for _, o := range c.Options {
		allowed[o.Value] = true
	}
	for _, v := range c.Values {
		if !allowed[v] {
			return fmt.Errorf("“%s” is not one of the choices", v)
		}
	}
	return nil
}

func (c *multiChoiceInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	var labels []string
	for _, o := range c.chosen() {
		labels = append(labels, html.EscapeString(o.Label))
	}
	return template.HTML(strings.Join(labels, ", ")), nil
}

func (c *multiChoiceInstance) TemplateData(context.Context) (any, error) { return c.chosen(), nil }

func (c *multiChoiceInstance) chosen() []ChoiceOption {
	chosen := make([]ChoiceOption, 0, len(c.Values))
	for _, v := range c.Values {
		for _, o := range c.Options {
			if o.Value == v {
				chosen = append(chosen, o)
			}
		}
	}
	return chosen
}

func (c *multiChoiceInstance) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(c, "multi_choice")
	v.Options = c.Options
	return v
}

// RegisterMultipleChoiceBlock registers a multiple choice block with the given options.
func RegisterMultipleChoiceBlock(typeID string, options ...ChoiceOption) streamfield.Block {
	return streamfield.RegisterBlock(&multiChoiceInstance{TypeID: typeID, Options: options})
}
