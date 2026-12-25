// Package blocks provides the built-in StreamField block types.
//
// RegisterAll registers those that need no configuration. The others are registered
// by name, with functions such as RegisterStructBlock, RegisterStreamBlock,
// RegisterChoiceBlock and RegisterPageChooser.
package blocks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"

	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

// All returns every built-in block that needs no configuration.
func All() []streamfield.Block {
	return []streamfield.Block{
		CharBlock{}, TextBlock{}, EmailBlock{}, IntegerBlock{}, FloatBlock{},
		DecimalBlock{}, RegexBlock{}, URLBlock{}, BooleanBlock{},
		DateBlock{}, TimeBlock{}, DateTimeBlock{}, RichTextBlock{}, RawHTMLBlock{},
		BlockQuoteBlock{}, PageChooserBlock{}, DocumentChooserBlock{},
		ImageChooserBlock{}, EmbedBlock{},
	}
}

func RegisterAll() {
	for _, b := range All() {
		if _, ok := streamfield.LookupBlock(b.Type()); !ok {
			streamfield.RegisterBlock(b)
		}
	}
}

// humanize turns a type ID like "struct.blog_card" into "Blog card".
func humanize(typeID string) string {
	s := typeID
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return typeID
	}
	r := []rune(s)
	r[0] = upperRune(r[0])
	return string(r)
}

func upperRune(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 'a' + 'A'
	}
	return r
}

const defaultCharMaxLength = 200

// CharBlock is a short string field. MaxLength 0 means the default of 200 characters.
type CharBlock struct {
	Value     string `json:"value"`
	MaxLength int    `json:"max_length,omitempty"`
}

func (b CharBlock) Type() string      { return "char" }
func (b CharBlock) ScalarKey() string { return "value" }
func (b CharBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Char", Icon: "text", Description: "Short text field", Category: "Field"}
}
func (b CharBlock) Validate() error {
	if n := utf8.RuneCountInString(b.Value); n > b.limit() {
		return fmt.Errorf("the text has %d characters, and the maximum is %d", n, b.limit())
	}
	return nil
}

func (b CharBlock) limit() int {
	if b.MaxLength > 0 {
		return b.MaxLength
	}
	return defaultCharMaxLength
}
func (b CharBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

type TextBlock struct {
	Value string `json:"value"`
}

func (b TextBlock) Type() string      { return "text" }
func (b TextBlock) ScalarKey() string { return "value" }
func (b TextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Text", Icon: "align-left", Description: "Long text field", Category: "Field"}
}
func (b TextBlock) Validate() error { return nil }
func (b TextBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

type EmailBlock struct {
	Value string `json:"value"`
}

func (b EmailBlock) Type() string      { return "email" }
func (b EmailBlock) ScalarKey() string { return "value" }
func (b EmailBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Email", Icon: "at", Description: "Email address", Category: "Field"}
}
func (b EmailBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !emailRe.MatchString(b.Value) {
		return fmt.Errorf("“%s” is not an email address", b.Value)
	}
	return nil
}
func (b EmailBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

type IntegerBlock struct {
	Value int64 `json:"value"`
}

func (b IntegerBlock) Type() string      { return "integer" }
func (b IntegerBlock) ScalarKey() string { return "value" }
func (b IntegerBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Integer", Icon: "hash", Description: "Whole number", Category: "Field"}
}
func (b IntegerBlock) Validate() error { return nil }
func (b IntegerBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(strconv.FormatInt(b.Value, 10)), nil
}

type FloatBlock struct {
	Value float64 `json:"value"`
}

func (b FloatBlock) Type() string      { return "float" }
func (b FloatBlock) ScalarKey() string { return "value" }
func (b FloatBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Float", Icon: "sigma", Description: "Decimal number (binary precision)", Category: "Field"}
}
func (b FloatBlock) Validate() error { return nil }
func (b FloatBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(strconv.FormatFloat(b.Value, 'f', -1, 64)), nil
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
func (b DecimalBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Decimal", Icon: "circle-dot", Description: "Exact decimal number", Category: "Field"}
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

// RegexBlock is a string that has to match Pattern as a whole. Hint tells editors how.
type RegexBlock struct {
	Pattern string `json:"-"`
	Hint    string `json:"-"`
	Value   string `json:"value"`

	typeID string
}

func (b RegexBlock) Type() string {
	if b.typeID != "" {
		return b.typeID
	}
	return "regex"
}
func (b RegexBlock) ScalarKey() string { return "value" }
func (b RegexBlock) Meta() streamfield.BlockMeta {
	meta := streamfield.BlockMeta{Label: humanize(b.Type()), Icon: "bracket", Description: b.Hint, Category: "Field"}
	if meta.Description == "" {
		meta.Description = "Text validated by a regular expression"
	}
	return meta
}
func (b RegexBlock) Validate() error {
	re, err := b.compiled()
	if err != nil {
		return err
	}
	if re.MatchString(b.Value) {
		return nil
	}
	if b.Hint != "" {
		return fmt.Errorf("“%s” does not have the expected format: %s", b.Value, b.Hint)
	}
	return fmt.Errorf("“%s” does not have the expected format", b.Value)
}

func (b RegexBlock) compiled() (*regexp.Regexp, error) {
	if b.Pattern == "" {
		return nil, fmt.Errorf("the block type %q has no pattern", b.Type())
	}
	re, err := regexp.Compile(`^(?:` + b.Pattern + `)$`)
	if err != nil {
		return nil, fmt.Errorf("the pattern %q of the block type %q is not valid: %w", b.Pattern, b.Type(), err)
	}
	return re, nil
}

// RegisterRegexBlock registers a RegexBlock under its own name. It panics on a bad pattern.
func RegisterRegexBlock(typeID, pattern, hint string) streamfield.Block {
	if typeID == "" {
		panic("streamfield: RegisterRegexBlock needs a name")
	}
	block := &RegexBlock{Pattern: pattern, Hint: hint, typeID: typeID}
	if _, err := block.compiled(); err != nil {
		panic("streamfield: " + err.Error())
	}
	streamfield.RegisterNamed(typeID, block, func() streamfield.Block {
		fresh := *block
		return &fresh
	})
	return block
}

func (b RegexBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

// URLBlock is an http(s) URL or a path that starts with "/".
type URLBlock struct {
	Value string `json:"value"`
}

func (b URLBlock) Type() string      { return "url" }
func (b URLBlock) ScalarKey() string { return "value" }
func (b URLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "URL", Icon: "link", Description: "Web address", Category: "Field"}
}
func (b URLBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !validURL(b.Value) {
		return notURL(b.Value)
	}
	return nil
}
func (b URLBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.Value), html.EscapeString(b.Value))), nil
}

type BooleanBlock struct {
	Value bool `json:"value"`
}

func (b BooleanBlock) Type() string      { return "boolean" }
func (b BooleanBlock) ScalarKey() string { return "value" }
func (b BooleanBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Boolean", Icon: "toggle-right", Description: "Yes / No", Category: "Field"}
}
func (b BooleanBlock) Validate() error { return nil }
func (b BooleanBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if b.Value {
		return template.HTML("true"), nil
	}
	return template.HTML("false"), nil
}

// DateBlock is a calendar date stored as "2006-01-02".
type DateBlock struct {
	Value string `json:"value"`
}

func (b DateBlock) Type() string      { return "date" }
func (b DateBlock) ScalarKey() string { return "value" }
func (b DateBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Date", Icon: "calendar", Description: "Calendar date", Category: "Field"}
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

// TimeBlock is a time of day stored as "15:04" or "15:04:05".
type TimeBlock struct {
	Value string `json:"value"`
}

func (b TimeBlock) Type() string      { return "time" }
func (b TimeBlock) ScalarKey() string { return "value" }
func (b TimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Time", Icon: "clock", Description: "Time of day", Category: "Field"}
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

// DateTimeBlock is a timestamp stored as RFC 3339, or without its zone and seconds.
type DateTimeBlock struct {
	Value string `json:"value"`
}

func (b DateTimeBlock) Type() string      { return "datetime" }
func (b DateTimeBlock) ScalarKey() string { return "value" }
func (b DateTimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "DateTime", Icon: "calendar-clock", Description: "Date and time", Category: "Field"}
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

// RichTextBlock is a richtext.RichText as a block.
type RichTextBlock struct {
	HTML string `json:"html"`
}

func (b RichTextBlock) Type() string      { return "rich_text" }
func (b RichTextBlock) ScalarKey() string { return "html" }
func (b RichTextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Rich Text", Icon: "type", Description: "Formatted text with links and media", Category: "Text"}
}
func (b RichTextBlock) Validate() error { return nil }
func (b RichTextBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	return richtext.HTML(ctx, b.HTML)
}

type richTextInstance struct {
	RichTextBlock
	typeID string
	offers richtext.Features
}

func (r *richTextInstance) Type() string { return r.typeID }
func (r *richTextInstance) Meta() streamfield.BlockMeta {
	m := r.RichTextBlock.Meta()
	m.Label = humanize(r.typeID)
	return m
}

// RegisterRichTextBlock registers a rich text block for richtext.Only or richtext.Without some features.
func RegisterRichTextBlock(typeID string, offers richtext.Features) streamfield.Block {
	inst := &richTextInstance{typeID: typeID, offers: offers}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &richTextInstance{typeID: typeID, offers: offers}
	})
	return inst
}

var rawHTMLPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	// Whatever is not listed is stripped. Never allow scripts or event handlers.
	p.AllowElements("div", "span", "p", "br", "strong", "em", "a", "ul", "ol",
		"li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th",
		"td", "hr", "section", "article", "header", "footer", "nav", "main", "aside")
	p.AllowAttrs("href", "title", "class", "id").OnElements("a", "div", "span",
		"section", "article", "header", "footer", "nav", "main", "aside", "p",
		"table", "img")
	p.AllowAttrs("src", "alt", "width", "height", "class").OnElements("img")
	richtext.AllowURLs(p)
	return p
}()

// RawHTMLBlock stores author HTML, which is sanitized on render.
type RawHTMLBlock struct {
	HTML string `json:"html"`
}

func (b RawHTMLBlock) Type() string      { return "raw_html" }
func (b RawHTMLBlock) ScalarKey() string { return "html" }
func (b RawHTMLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Raw HTML", Icon: "code-2", Description: "Dangerous: raw HTML, admin only", Category: "Advanced"}
}
func (b RawHTMLBlock) Validate() error { return nil }
func (b RawHTMLBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	return richtext.Resolve(ctx, rawHTMLPolicy.Sanitize(b.HTML)), nil
}

// BlockQuoteBlock renders a quote with an optional citation.
type BlockQuoteBlock struct {
	Content  string `json:"content"`
	Citation string `json:"citation"`
}

func (b BlockQuoteBlock) Type() string { return "block_quote" }
func (b BlockQuoteBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Block Quote", Icon: "quote", Description: "Quoted text with citation", Category: "Text"}
}
func (b BlockQuoteBlock) Validate() error {
	if b.Content == "" {
		return errors.New("the quote is empty")
	}
	return nil
}
func (b BlockQuoteBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	out := "<blockquote><p>" + html.EscapeString(b.Content) + "</p>"
	if b.Citation != "" {
		out += "<cite>— " + html.EscapeString(b.Citation) + "</cite>"
	}
	return template.HTML(out + "</blockquote>"), nil
}

type ChoiceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type choiceInstance struct {
	TypeID  string         `json:"-"`
	Options []ChoiceOption `json:"-"`
	Value   string         `json:"value"`
}

func (c *choiceInstance) Type() string      { return c.TypeID }
func (c *choiceInstance) ScalarKey() string { return "value" }
func (c *choiceInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "list", Description: "Single choice field", Category: "Field"}
}
func (c *choiceInstance) Validate() error {
	if c.Value == "" {
		return nil
	}
	for _, o := range c.Options {
		if o.Value == c.Value {
			return nil
		}
	}
	return fmt.Errorf("“%s” is not one of the choices", c.Value)
}
func (c *choiceInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(c.chosen(c.Value).Label)), nil
}

// RegisterChoiceBlock registers a single choice block with the given options.
func RegisterChoiceBlock(typeID string, options ...ChoiceOption) streamfield.Block {
	inst := &choiceInstance{TypeID: typeID, Options: options}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &choiceInstance{TypeID: typeID, Options: options}
	})
	return inst
}

type multiChoiceInstance struct {
	TypeID  string         `json:"-"`
	Options []ChoiceOption `json:"-"`
	Values  []string       `json:"values"`
}

func (c *multiChoiceInstance) Type() string      { return c.TypeID }
func (c *multiChoiceInstance) ScalarKey() string { return "values" }
func (c *multiChoiceInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "list-checks", Description: "Multiple choice field", Category: "Field"}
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
	labels := make([]string, 0, len(c.Values))
	for _, v := range c.Values {
		for _, o := range c.Options {
			if o.Value == v {
				labels = append(labels, html.EscapeString(o.Label))
			}
		}
	}
	return template.HTML(strings.Join(labels, ", ")), nil
}

// RegisterMultipleChoiceBlock registers a multiple choice block with the given options.
func RegisterMultipleChoiceBlock(typeID string, options ...ChoiceOption) streamfield.Block {
	inst := &multiChoiceInstance{TypeID: typeID, Options: options}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &multiChoiceInstance{TypeID: typeID, Options: options}
	})
	return inst
}

// StructField is one named field of a struct block.
type StructField struct {
	// Name is the JSON key of this field in the stored value.
	Name string
	// Block sets the type of this field.
	Block streamfield.Block
	// Default pre-fills this field when a new block is added: a literal value, or a
	// func() any that computes one.
	Default any
}

// resolveDefault returns the concrete default for d, calling it if it is a func() any.
func resolveDefault(d any) (any, bool) {
	if d == nil {
		return nil, false
	}
	if f, ok := d.(func() any); ok {
		rv := reflect.ValueOf(f)
		if rv.Kind() == reflect.Func && rv.IsNil() { // typed-nil func inside an any
			return nil, false
		}
		return f(), true
	}
	return d, true
}

// isChooserType reports whether a block references another record. Such a block takes
// no default, which would select real data the author never chose.
func isChooserType(b streamfield.Block) bool {
	switch b.Type() {
	case "page_chooser", "document_chooser", "image_chooser":
		return true
	}
	if _, constrained := streamfield.BlockConstraints(b); constrained {
		return true // a registered chooser, whatever it was named
	}
	return strings.HasPrefix(b.Type(), "snippet_ref.")
}

// defaultPayload converts a resolved default to the block's stored JSON shape. A map
// is taken to be in that shape already.
func defaultPayload(b streamfield.Block, val any) any {
	if _, isPayload := val.(map[string]any); isPayload {
		return val
	}
	if _, scalar := b.(streamfield.ScalarBlock); scalar {
		return val
	}
	if key, ok := b.(streamfield.RawDefaulter); ok {
		return map[string]any{key.DefaultKey(): val}
	}
	return val
}

// checkStructDefaults panics if a declared default does not fit its field's block.
func checkStructDefaults(typeID string, fields []StructField) {
	for _, f := range fields {
		val, ok := resolveDefault(f.Default)
		if !ok {
			continue
		}
		if isChooserType(f.Block) {
			panic(fmt.Sprintf("streamfield: block %q field %q is a chooser; defaults must not point at records", typeID, f.Name))
		}
		val = defaultPayload(f.Block, val)
		raw, err := json.Marshal(val)
		if err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default does not marshal to JSON: %v", typeID, f.Name, err))
		}
		fresh, err := streamfield.Decode(f.Block, raw)
		if err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default %s does not fit %q: %v", typeID, f.Name, string(raw), f.Block.Type(), err))
		}
		if err := fresh.Validate(); err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default %s fails validation: %v", typeID, f.Name, string(raw), err))
		}
	}
}

type structInstance struct {
	typeID string
	fields []StructField
	vals   map[string]json.RawMessage
}

func (s *structInstance) UnmarshalJSON(data []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	s.vals = m
	return nil
}

func (s *structInstance) fieldBlock(name string) streamfield.Block {
	for _, f := range s.fields {
		if f.Name == name {
			return f.Block
		}
	}
	return nil
}

// CanonicaliseNested canonicalises the declared fields and leaves other keys alone.
func (s *structInstance) CanonicaliseNested(raw json.RawMessage, canonicalise streamfield.CanonicaliseFunc) json.RawMessage {
	var vals map[string]json.RawMessage
	if err := json.Unmarshal(raw, &vals); err != nil {
		return raw
	}
	changed := false
	for name, value := range vals {
		next := canonicalise(s.fieldBlock(name), value)
		if !bytes.Equal(next, value) {
			vals[name] = next
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(vals)
	if err != nil {
		return raw
	}
	return out
}

func (s structInstance) MarshalJSON() ([]byte, error) {
	vals := s.vals
	if vals == nil {
		vals = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(vals)
	if err != nil {
		return nil, err
	}
	return s.CanonicaliseNested(raw, streamfield.FlatPayload), nil
}

func (s *structInstance) Type() string { return s.typeID }
func (s *structInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(s.typeID), Icon: "braces", Description: "Named group of fields", Category: "Structure"}
}

// Validate checks each present field. Absent fields are optional, and unknown keys
// are ignored for forward compatibility.
func (s *structInstance) Validate() error {
	for _, f := range s.fields {
		raw, ok := s.vals[f.Name]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if err := streamfield.ValidatePayload(f.Block, raw); err != nil {
			return fmt.Errorf("%s: %w", humanize(f.Name), err)
		}
	}
	return nil
}

func (s *structInstance) KeepValid() {
	for _, f := range s.fields {
		if raw, sent := s.vals[f.Name]; sent {
			if part, ok := streamfield.ValidPart(f.Block, raw); ok {
				s.vals[f.Name] = part
			} else {
				delete(s.vals, f.Name)
			}
		}
	}
}

// RenderPublic puts each field but yes and no into an element with its name as the class.
func (s *structInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	var out strings.Builder
	var failed []error
	for _, f := range s.fields {
		b, err := streamfield.Decode(f.Block, s.vals[f.Name])
		if _, flag := b.(*BooleanBlock); err == nil && !flag {
			var shown template.HTML
			if shown, err = streamfield.Render(ctx, b); shown != "" {
				fmt.Fprintf(&out, `<div class="%s">%s</div>`, html.EscapeString(f.Name), shown)
			}
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	if out.Len() == 0 {
		return "", errors.Join(failed...)
	}
	name := s.typeID[strings.LastIndexByte(s.typeID, '.')+1:]
	return template.HTML(fmt.Sprintf(`<div class="%s">%s</div>`, html.EscapeString(name), out.String())), errors.Join(failed...)
}

// RegisterStructBlock registers a named group of fields. It panics if a field's
// default does not fit its block.
func RegisterStructBlock(typeID string, fields ...StructField) streamfield.Block {
	inst := &structInstance{typeID: typeID, fields: fields}
	checkStructDefaults(typeID, fields)
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &structInstance{typeID: typeID, fields: fields}
	})
	return inst
}

// streamInstance is an ordered list of blocks from an allowed set.
type streamInstance struct {
	typeID  string
	allowed []streamfield.Block
	items   []streamfield.TypedBlock
}

// itemsFromWire parses {"items":[...]} or a bare array.
func itemsFromWire(data []byte) ([]streamfield.TypedBlock, error) {
	var wire struct {
		Items []streamfield.TypedBlock `json:"items"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		var items []streamfield.TypedBlock
		if aerr := json.Unmarshal(data, &items); aerr != nil {
			return nil, err
		}
		wire.Items = items
	}
	return wire.Items, nil
}

// canonicalItems canonicalises every nested payload and reports whether any changed.
func canonicalItems(items []streamfield.TypedBlock, canonicalise streamfield.CanonicaliseFunc) ([]streamfield.TypedBlock, bool) {
	changed := false
	for i := range items {
		b, found := streamfield.LookupBlock(items[i].Type)
		if !found {
			continue
		}
		next := canonicalise(b, items[i].Value)
		if !bytes.Equal(next, items[i].Value) {
			items[i].Value = next
			changed = true
		}
	}
	return items, changed
}

func (s *streamInstance) UnmarshalJSON(data []byte) error {
	items, err := itemsFromWire(data)
	if err != nil {
		return err
	}
	s.items, _ = canonicalItems(items, streamfield.FlatPayload)
	return nil
}

func (s *streamInstance) CanonicaliseNested(raw json.RawMessage, canonicalise streamfield.CanonicaliseFunc) json.RawMessage {
	items, err := itemsFromWire(raw)
	if err != nil {
		return raw
	}
	items, changed := canonicalItems(items, canonicalise)
	if !changed {
		return raw
	}
	out, err := json.Marshal(struct {
		Items []streamfield.TypedBlock `json:"items"`
	}{Items: items})
	if err != nil {
		return raw
	}
	return out
}

func (s streamInstance) MarshalJSON() ([]byte, error) {
	if s.items == nil {
		s.items = []streamfield.TypedBlock{}
	}
	return json.Marshal(struct {
		Items []streamfield.TypedBlock `json:"items"`
	}{Items: s.items})
}

func (s *streamInstance) Type() string { return s.typeID }
func (s *streamInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(s.typeID), Icon: "list-tree", Description: "Nested list of blocks", Category: "Structure"}
}

func (s *streamInstance) Validate() error {
	return streamfield.ValidateItems(s.allowed, s.items)
}

func (s *streamInstance) KeepValid() { s.items = streamfield.ValidItems(s.allowed, s.items) }

func (s *streamInstance) decode(item streamfield.TypedBlock) (streamfield.Block, error) {
	return streamfield.DecodeItem(s.allowed, item)
}

func (s *streamInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	return streamfield.RenderItems(ctx, s.items, s.decode)
}

// RegisterStreamBlock registers a nested list of the allowed blocks.
func RegisterStreamBlock(typeID string, allowed ...streamfield.Block) streamfield.Block {
	inst := &streamInstance{typeID: typeID, allowed: allowed}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &streamInstance{typeID: typeID, allowed: allowed}
	})
	return inst
}

type PageChooserBlock struct {
	PageID uint `json:"page_id"`
}

func (b PageChooserBlock) Type() string      { return "page_chooser" }
func (b PageChooserBlock) ScalarKey() string { return "page_id" }
func (b PageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Page Chooser", Icon: "link", Description: "Link to a page", Category: "Chooser"}
}
func (b PageChooserBlock) Validate() error { return nil }
func (b PageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.PageID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Page
	if resolver == nil {
		return "", errors.New("page chooser requires a page resolver in the render context")
	}
	href, title, err := resolver(ctx, b.PageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(title))), nil
}

type DocumentChooserBlock struct {
	DocumentID uint `json:"document_id"`
}

func (b DocumentChooserBlock) Type() string      { return "document_chooser" }
func (b DocumentChooserBlock) ScalarKey() string { return "document_id" }
func (b DocumentChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Document Chooser", Icon: "file", Description: "Downloadable document", Category: "Chooser"}
}
func (b DocumentChooserBlock) Validate() error { return nil }
func (b DocumentChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.DocumentID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Document
	if resolver == nil {
		return "", errors.New("document chooser requires a document resolver in the render context")
	}
	href, title, err := resolver(ctx, b.DocumentID)
	if err != nil {
		return "", err
	}
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Download document"
	}
	return template.HTML(fmt.Sprintf(`<a class="document-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(label))), nil
}

type ImageChooserBlock struct {
	ImageID uint `json:"image_id"`
}

func (b ImageChooserBlock) Type() string      { return "image_chooser" }
func (b ImageChooserBlock) ScalarKey() string { return "image_id" }
func (b ImageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Image Chooser", Icon: "image", Description: "Image from the media library", Category: "Chooser"}
}
func (b ImageChooserBlock) Validate() error { return nil }
func (b ImageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.ImageID == 0 {
		return "", nil
	}
	resolver := streamfield.ResolversFrom(ctx).Media
	if resolver == nil {
		return "", errors.New("image chooser requires a media resolver in the render context")
	}
	p, err := resolver(ctx, b.ImageID, "")
	if err != nil {
		return "", err
	}
	return p.HTML(), nil
}

// snippetRefInstance references one snippet of a type fixed at registration.
type snippetRefInstance struct {
	TypeID      string `json:"-"`
	Table       string `json:"-"`
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
}

func (c *snippetRefInstance) Type() string       { return c.TypeID }
func (c *snippetRefInstance) DefaultKey() string { return "snippet_id" }
func (c *snippetRefInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "boxes", Description: "Reference to one snippet of the registered type", Category: "Chooser"}
}
func (c *snippetRefInstance) Validate() error {
	if c.SnippetID != 0 && c.SnippetType != c.Table {
		return fmt.Errorf("the snippet has to be one of “%s”", c.Table)
	}
	return nil
}
func (c *snippetRefInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	if c.SnippetID == 0 {
		return "", nil
	}
	renderer := streamfield.ResolversFrom(ctx).Snippet
	if renderer == nil {
		return "", errors.New("snippet ref requires a snippet renderer in the render context")
	}
	return renderer(ctx, c.SnippetType, c.SnippetID)
}

// RegisterSnippetChooser registers a reference to one snippet of proto's type. The
// type ID is saved with the content, so renaming it orphans existing blocks.
func RegisterSnippetChooser(typeID string, proto snippet.SnippetInterface) streamfield.Block {
	table := proto.TableName()
	inst := &snippetRefInstance{TypeID: typeID, Table: table}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &snippetRefInstance{TypeID: typeID, Table: table}
	})
	return inst
}

// EmbedBlock embeds media by URL: YouTube and Vimeo in a player, the rest as a link.
type EmbedBlock struct {
	URL string `json:"url"`
}

func (b EmbedBlock) Type() string      { return "embed" }
func (b EmbedBlock) ScalarKey() string { return "url" }
func (b EmbedBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Embed", Icon: "video", Description: "Embedded video or media", Category: "Media"}
}
func (b EmbedBlock) Validate() error {
	if b.URL == "" {
		return errors.New("the URL is empty")
	}
	if !validURL(b.URL) {
		return notURL(b.URL)
	}
	return nil
}

// embedSrc converts a YouTube/Vimeo watch URL to its embeddable player URL.
func embedSrc(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.youtube.com", "youtube.com":
		id := u.Query().Get("v")
		if id == "" && strings.HasPrefix(u.Path, "/embed/") {
			id = strings.TrimPrefix(u.Path, "/embed/")
		}
		if id == "" {
			return "", false
		}
		return "https://www.youtube-nocookie.com/embed/" + id, true
	case "youtu.be":
		id := strings.TrimPrefix(u.Path, "/")
		if id == "" {
			return "", false
		}
		return "https://www.youtube-nocookie.com/embed/" + id, true
	case "vimeo.com", "player.vimeo.com":
		id := strings.TrimPrefix(u.Path, "/")
		if id == "" {
			return "", false
		}
		return "https://player.vimeo.com/video/" + id, true
	default:
		return "", false
	}
}

// Player is the address of the video in the player of YouTube or Vimeo, or "".
func (b EmbedBlock) Player() string {
	src, _ := embedSrc(b.URL)
	return src
}

func (b EmbedBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if src := b.Player(); src != "" {
		return template.HTML(fmt.Sprintf(
			`<iframe class="embed" src="%s" width="560" height="315" frameborder="0" allowfullscreen></iframe>`,
			html.EscapeString(src))), nil
	}
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.URL), html.EscapeString(b.URL))), nil
}

func notURL(value string) error {
	return fmt.Errorf("“%s” is not a URL such as https://example.com or a path such as /news", value)
}

func validURL(u string) bool {
	if u == "" {
		return false
	}
	if strings.HasPrefix(u, "/") {
		return true
	}
	parsed, err := url.ParseRequestURI(u)
	if err != nil {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}
