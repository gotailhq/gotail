package blocks

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"slices"
	"time"

	"gotail.org/core/streamfield"
)

// DateBlock is a calendar date stored as "2006-01-02".
type DateBlock struct {
	Value string `json:"value"`
}

func (b DateBlock) Type() string      { return "date" }
func (b DateBlock) ScalarKey() string { return "value" }
func (b DateBlock) String() string    { return b.Value }

func (b DateBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Date", Icon: "calendar", Description: "A day", Category: "Values"}
}

func (b DateBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if timeIn(b.Value, dateLayouts).IsZero() {
		return fmt.Errorf("“%s” is not a date such as 2026-01-31", b.Value)
	}
	return nil
}

func (b DateBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b DateBlock) TemplateData(context.Context) (any, error) { return Moment(b.Value), nil }

func (b DateBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "date")
}

// TimeBlock is a time of day stored as "15:04" or "15:04:05".
type TimeBlock struct {
	Value string `json:"value"`
}

func (b TimeBlock) Type() string      { return "time" }
func (b TimeBlock) ScalarKey() string { return "value" }
func (b TimeBlock) String() string    { return b.Value }

func (b TimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Time", Icon: "clock", Description: "A time of day", Category: "Values"}
}

func (b TimeBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if timeIn(b.Value, timeLayouts).IsZero() {
		return fmt.Errorf("“%s” is not a time such as 14:30", b.Value)
	}
	return nil
}

func (b TimeBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b TimeBlock) TemplateData(context.Context) (any, error) { return Moment(b.Value), nil }

func (b TimeBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "time")
}

// DateTimeBlock is a timestamp stored as RFC 3339, or without its zone and seconds.
type DateTimeBlock struct {
	Value string `json:"value"`
}

func (b DateTimeBlock) Type() string      { return "datetime" }
func (b DateTimeBlock) ScalarKey() string { return "value" }
func (b DateTimeBlock) String() string    { return b.Value }

func (b DateTimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Date and time", Icon: "calendar-clock", Description: "A day and a time", Category: "Values"}
}

func (b DateTimeBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if timeIn(b.Value, dateTimeLayouts).IsZero() {
		return fmt.Errorf("“%s” is not a date and time such as 2026-01-31T14:30", b.Value)
	}
	return nil
}

func (b DateTimeBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b DateTimeBlock) TemplateData(context.Context) (any, error) {
	return Moment(b.Value), nil
}

func (b DateTimeBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "datetime")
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
