package blocks

import (
	"context"
	"html/template"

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
