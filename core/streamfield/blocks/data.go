package blocks

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
)

// TemplateData gives a template the value alone: {{.}} is a text, a number, a Moment.
func (b CharBlock) TemplateData(context.Context) (any, error)    { return b.Value, nil }
func (b TextBlock) TemplateData(context.Context) (any, error)    { return b.Value, nil }
func (b EmailBlock) TemplateData(context.Context) (any, error)   { return b.Value, nil }
func (b IntegerBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }
func (b FloatBlock) TemplateData(context.Context) (any, error)   { return b.Value, nil }
func (b DecimalBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }
func (b RegexBlock) TemplateData(context.Context) (any, error)   { return b.Value, nil }
func (b URLBlock) TemplateData(context.Context) (any, error)     { return b.Value, nil }
func (b BooleanBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }
func (b DateBlock) TemplateData(context.Context) (any, error)    { return Moment(b.Value), nil }
func (b TimeBlock) TemplateData(context.Context) (any, error)    { return Moment(b.Value), nil }
func (b DateTimeBlock) TemplateData(context.Context) (any, error) {
	return Moment(b.Value), nil
}

func (n *numberInstance) TemplateData(context.Context) (any, error) {
	if n.Value == nil {
		return zeroNumberValue(n.kind), nil
	}
	return n.Value, nil
}

var (
	dateLayouts     = []string{"2006-01-02"}
	timeLayouts     = []string{"15:04:05", "15:04"}
	dateTimeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04"}
)

func timeIn(value string, layouts []string) time.Time {
	for _, layout := range layouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Moment is a day, a time or both, such as "2026-10-30". An empty one is false and prints nothing.
type Moment string

func (m Moment) Time() time.Time {
	return timeIn(string(m), slices.Concat(dateLayouts, timeLayouts, dateTimeLayouts))
}

func (m Moment) Format(layout string) string {
	if t := m.Time(); !t.IsZero() {
		return t.Format(layout)
	}
	return ""
}

func (b RichTextBlock) TemplateData(ctx context.Context) (any, error) { return b.RenderPublic(ctx) }
func (b RawHTMLBlock) TemplateData(ctx context.Context) (any, error)  { return b.RenderPublic(ctx) }
func (s *streamInstance) TemplateData(ctx context.Context) (any, error) {
	out, err := s.RenderPublic(ctx)
	if err != nil {
		slog.Error("gotail: streamfield: blocks left out", "in", s.typeID, "error", err)
	}
	return out, nil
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

func (c *multiChoiceInstance) TemplateData(context.Context) (any, error) {
	chosen := make([]ChoiceOption, 0, len(c.Values))
	for _, v := range c.Values {
		for _, o := range c.Options {
			if o.Value == v {
				chosen = append(chosen, o)
			}
		}
	}
	return chosen, nil
}

// TemplateData has every field. One that fails is as if it had not been filled in.
func (s *structInstance) TemplateData(ctx context.Context) (any, error) {
	data := make(map[string]any, len(s.fields))
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if err != nil {
			b = f.Block
		}
		value, failed := streamfield.Data(ctx, b)
		if err = errors.Join(err, failed); err != nil {
			slog.Error("gotail: streamfield: a field left out", "in", s.typeID, "field", f.Name, "error", err)
		}
		if ref, ok := b.(*snippetRefInstance); ok && value == nil {
			value = snippet.Empty(ref.Table) // so that {{.author.Name}} prints nothing
		}
		data[f.Name] = value
	}
	return data, nil
}

func (b ImageChooserBlock) TemplateData(context.Context) (any, error) {
	return media.ImageRef(b.ImageID), nil
}

func (i *imageChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if i.ImageID != 0 {
		if err := i.check(ctx); err != nil {
			return media.ImageRef(0), refusal(err)
		}
	}
	return media.ImageRef(i.ImageID), nil
}

func (b DocumentChooserBlock) TemplateData(context.Context) (any, error) {
	return media.DocumentRef(b.DocumentID), nil
}

func (d *documentChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if d.DocumentID != 0 {
		if err := d.check(ctx); err != nil {
			return media.DocumentRef(0), refusal(err)
		}
	}
	return media.DocumentRef(d.DocumentID), nil
}

// TemplateData is the page, of its own type, or nil when it is not online.
func (b PageChooserBlock) TemplateData(ctx context.Context) (any, error) {
	return livePage(ctx, b.PageID)
}

func (p *pageChooserInstance) TemplateData(ctx context.Context) (any, error) {
	if p.PageID != 0 {
		if err := p.check(ctx); err != nil {
			return nil, refusal(err)
		}
	}
	return livePage(ctx, p.PageID)
}

func livePage(ctx context.Context, id uint) (any, error) {
	if p, err := page.FindLive(ctx, id); p != nil || err != nil {
		return p, err
	}
	return nil, nil
}

func (c *snippetRefInstance) TemplateData(ctx context.Context) (any, error) {
	if c.SnippetID == 0 {
		return nil, nil
	}
	row, err := snippet.Find(c.Table, c.SnippetID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err == nil {
		streamfield.Bind(ctx, row)
	}
	return row, err
}
