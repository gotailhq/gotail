// Package blocks provides the built-in StreamField block types.
// The set is organized as follows:
//
//   - Field primitives: CharBlock, TextBlock, EmailBlock, IntegerBlock,
//     FloatBlock, DecimalBlock, RegexBlock, URLBlock, BooleanBlock, DateBlock,
//     TimeBlock, DateTimeBlock, RichTextBlock, RawHTMLBlock, BlockQuoteBlock.
//   - Chooser blocks: PageChooserBlock, DocumentChooserBlock,
//     ImageChooserBlock, EmbedBlock. Snippet references are registered by
//     name against exactly one snippet type (RegisterSnippetRefBlock).
//   - Composition blocks (registered by name): StructBlock and StreamBlock.
//   - Configurable choice blocks (registered by name): ChoiceBlock and
//     MultipleChoiceBlock.
//
// Self-describing blocks are registered with RegisterAll; configurable blocks
// carry per-instance configuration (fields, allowed types, choices) that is
// captured at registration time and not serialized.
package blocks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/a-h/templ"
	"github.com/microcosm-cc/bluemonday"

	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
)

// RegisterAll registers every built-in self-describing block type with the
// global registry. It is idempotent: types already registered (for example
// when gotail.New runs more than once in a process) are left untouched.
// Configurable blocks (struct, stream, choice, multiple_choice) must be
// registered by name — see RegisterStructBlock, RegisterStreamBlock,
// RegisterChoiceBlock, RegisterMultipleChoiceBlock.
func RegisterAll() {
	for _, b := range []streamfield.Block{
		CharBlock{}, TextBlock{}, EmailBlock{}, IntegerBlock{}, FloatBlock{},
		DecimalBlock{}, RegexBlock{}, URLBlock{}, BooleanBlock{},
		DateBlock{}, TimeBlock{}, DateTimeBlock{}, RichTextBlock{}, RawHTMLBlock{},
		BlockQuoteBlock{}, PageChooserBlock{}, DocumentChooserBlock{},
		ImageChooserBlock{}, EmbedBlock{},
	} {
		if _, ok := streamfield.LookupBlock(b.Type()); !ok {
			streamfield.RegisterBlock(b)
		}
	}
}

// formFragment wraps a static HTML fragment as a templ.Component. Block admin
// forms are simple field fragments; the StreamField editor composes them into
// block cards.
func formFragment(inner string) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, rw io.Writer) error {
		_, err := io.WriteString(rw, inner)
		return err
	})
}

// humanize turns a type ID like "struct.blog_card" into "Blog Card".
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

// ---------------------------------------------------------------------------
// Field primitives
// ---------------------------------------------------------------------------

const defaultCharMaxLength = 200

// CharBlock is a short string field. MaxLength 0 means
// the default of 200 characters.
type CharBlock struct {
	Value     string `json:"value"`
	MaxLength int    `json:"max_length,omitempty"`
}

func (b CharBlock) Type() string { return "char" }
func (b CharBlock) DefaultKey() string { return "value" }
func (b CharBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Char", Icon: "text", Description: "Short text field", Category: "Field"}
}
func (b CharBlock) Validate() error {
	limit := b.MaxLength
	if limit <= 0 {
		limit = defaultCharMaxLength
	}
	if n := utf8.RuneCountInString(b.Value); n > limit {
		return fmt.Errorf("value is %d characters, max is %d", n, limit)
	}
	return nil
}
func (b CharBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b CharBlock) AdminForm() templ.Component {
	max := b.MaxLength
	if max <= 0 {
		max = defaultCharMaxLength
	}
	return formFragment(fmt.Sprintf(`<div class="block-form"><label>Value <input type="text" name="value" maxlength="%d"></label></div>`, max))
}

// TextBlock is a long text field with no length limit.
type TextBlock struct {
	Value string `json:"value"`
}

func (b TextBlock) Type() string { return "text" }
func (b TextBlock) DefaultKey() string { return "value" }
func (b TextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Text", Icon: "align-left", Description: "Long text field", Category: "Field"}
}
func (b TextBlock) Validate() error { return nil }
func (b TextBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b TextBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <textarea name="value" rows="4"></textarea></label></div>`)
}

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// EmailBlock is a validated email address field.
type EmailBlock struct {
	Value string `json:"value"`
}

func (b EmailBlock) Type() string { return "email" }
func (b EmailBlock) DefaultKey() string { return "value" }
func (b EmailBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Email", Icon: "at", Description: "Email address", Category: "Field"}
}
func (b EmailBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !emailRe.MatchString(b.Value) {
		return fmt.Errorf("invalid email address %q", b.Value)
	}
	return nil
}
func (b EmailBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b EmailBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="email" name="value"></label></div>`)
}

// IntegerBlock is a signed 64-bit integer field.
type IntegerBlock struct {
	Value int64 `json:"value"`
}

func (b IntegerBlock) Type() string { return "integer" }
func (b IntegerBlock) DefaultKey() string { return "value" }
func (b IntegerBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Integer", Icon: "hash", Description: "Whole number", Category: "Field"}
}
func (b IntegerBlock) Validate() error { return nil }
func (b IntegerBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(strconv.FormatInt(b.Value, 10)), nil
}
func (b IntegerBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="number" step="1" name="value"></label></div>`)
}

// FloatBlock is an IEEE-754 float field.
type FloatBlock struct {
	Value float64 `json:"value"`
}

func (b FloatBlock) Type() string { return "float" }
func (b FloatBlock) DefaultKey() string { return "value" }
func (b FloatBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Float", Icon: "sigma", Description: "Decimal number (binary precision)", Category: "Field"}
}
func (b FloatBlock) Validate() error { return nil }
func (b FloatBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(strconv.FormatFloat(b.Value, 'f', -1, 64)), nil
}
func (b FloatBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="number" step="any" name="value"></label></div>`)
}

var decimalRe = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// DecimalBlock is an exact decimal number stored as a string.
// String storage avoids binary float rounding.
type DecimalBlock struct {
	Value string `json:"value"`
}

func (b DecimalBlock) Type() string { return "decimal" }
func (b DecimalBlock) DefaultKey() string { return "value" }
func (b DecimalBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Decimal", Icon: "circle-dot", Description: "Exact decimal number", Category: "Field"}
}
func (b DecimalBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !decimalRe.MatchString(b.Value) {
		return fmt.Errorf("invalid decimal number %q", b.Value)
	}
	return nil
}
func (b DecimalBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b DecimalBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="text" name="value" placeholder="123.45"></label></div>`)
}

// RegexBlock is a string validated against a regular expression.
// The pattern must full-match the value.
type RegexBlock struct {
	Pattern string `json:"pattern"`
	Value   string `json:"value"`
}

func (b RegexBlock) Type() string { return "regex" }
func (b RegexBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Regex", Icon: "bracket", Description: "Text validated by a regular expression", Category: "Field"}
}
func (b RegexBlock) Validate() error {
	if b.Pattern == "" {
		return errors.New("pattern is required")
	}
	re, err := regexp.Compile(`^` + b.Pattern + `$`)
	if err != nil {
		return fmt.Errorf("invalid pattern %q: %w", b.Pattern, err)
	}
	if !re.MatchString(b.Value) {
		return fmt.Errorf("value %q does not match pattern %q", b.Value, b.Pattern)
	}
	return nil
}
func (b RegexBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b RegexBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<label>Pattern <input type="text" name="pattern"></label>` +
		`<label>Value <input type="text" name="value"></label></div>`)
}

// URLBlock is a validated URL (absolute http(s) or relative path).
type URLBlock struct {
	Value string `json:"value"`
}

func (b URLBlock) Type() string { return "url" }
func (b URLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "URL", Icon: "link", Description: "Web address", Category: "Field"}
}
func (b URLBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if !validURL(b.Value) {
		return fmt.Errorf("invalid URL %q", b.Value)
	}
	return nil
}
func (b URLBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.Value), html.EscapeString(b.Value))), nil
}
func (b URLBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="url" name="value"></label></div>`)
}

// BooleanBlock is a true/false field.
type BooleanBlock struct {
	Value bool `json:"value"`
}

func (b BooleanBlock) Type() string { return "boolean" }
func (b BooleanBlock) DefaultKey() string { return "value" }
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
func (b BooleanBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label><input type="checkbox" name="value"> Yes</label></div>`)
}

// DateBlock is a calendar date stored as "2006-01-02".
type DateBlock struct {
	Value string `json:"value"`
}

func (b DateBlock) Type() string { return "date" }
func (b DateBlock) DefaultKey() string { return "value" }
func (b DateBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Date", Icon: "calendar", Description: "Calendar date", Category: "Field"}
}
func (b DateBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", b.Value); err != nil {
		return fmt.Errorf("invalid date %q (want YYYY-MM-DD)", b.Value)
	}
	return nil
}
func (b DateBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b DateBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="date" name="value"></label></div>`)
}

// TimeBlock is a time of day stored as "15:04" or "15:04:05".
type TimeBlock struct {
	Value string `json:"value"`
}

func (b TimeBlock) Type() string { return "time" }
func (b TimeBlock) DefaultKey() string { return "value" }
func (b TimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Time", Icon: "clock", Description: "Time of day", Category: "Field"}
}
func (b TimeBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if _, err := time.Parse(layout, b.Value); err == nil {
			return nil
		}
	}
	return fmt.Errorf("invalid time %q (want HH:MM or HH:MM:SS)", b.Value)
}
func (b TimeBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b TimeBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="time" name="value"></label></div>`)
}

// DateTimeBlock is a full timestamp stored as RFC 3339.
type DateTimeBlock struct {
	Value string `json:"value"`
}

func (b DateTimeBlock) Type() string { return "datetime" }
func (b DateTimeBlock) DefaultKey() string { return "value" }
func (b DateTimeBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "DateTime", Icon: "calendar-clock", Description: "Date and time", Category: "Field"}
}
func (b DateTimeBlock) Validate() error {
	if b.Value == "" {
		return nil
	}
	// Accept full RFC 3339 or the seconds-less shape the SPA date controls
	// submit (same lenient parsing as model datetime fields).
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04"} {
		if _, err := time.Parse(layout, b.Value); err == nil {
			return nil
		}
	}
	return fmt.Errorf("invalid datetime %q", b.Value)
}
func (b DateTimeBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}
func (b DateTimeBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Value <input type="datetime-local" name="value"></label></div>`)
}

// ---------------------------------------------------------------------------
// Rich text and raw HTML
// ---------------------------------------------------------------------------

// RichTextBlock stores editor-produced HTML, sanitized on render with the
// shared richtext.Policy (same rules as richtext.RichText fields).
type RichTextBlock struct {
	HTML string `json:"html"`
}

func (b RichTextBlock) Type() string { return "rich_text" }
func (b RichTextBlock) DefaultKey() string { return "html" }
func (b RichTextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Rich Text", Icon: "type", Description: "Formatted text with links and media", Category: "Text"}
}
func (b RichTextBlock) Validate() error { return nil }
func (b RichTextBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return richtext.RichText(b.HTML).HTML(), nil
}
func (b RichTextBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>Content <textarea name="html" rows="6"></textarea></label>` +
		`<script type="text/plain" data-richtext="true">rich text editor mounts here</script></div>`)
}

var rawHTMLPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	// Allow a broad set of structural elements, but never scripts or inline
	// event handlers (bluemonday strips those by default). Flagged as
	// dangerous in the admin UI; still sanitized on render.
	p.AllowElements("div", "span", "p", "br", "strong", "em", "a", "ul", "ol",
		"li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th",
		"td", "section", "article", "header", "footer", "nav", "main", "aside")
	p.AllowAttrs("href", "title", "class", "id").OnElements("a", "div", "span",
		"section", "article", "header", "footer", "nav", "main", "aside", "p",
		"table", "img")
	p.AllowAttrs("src", "alt", "width", "height", "class").OnElements("img")
	// Strip unsafe link schemes (javascript:, data:, ...).
	p.AllowURLSchemes("http", "https")
	return p
}()

// RawHTMLBlock stores author HTML. It is admin-only and flagged as dangerous;
// rendering always passes through bluemonday sanitization.
type RawHTMLBlock struct {
	HTML string `json:"html"`
}

func (b RawHTMLBlock) Type() string { return "raw_html" }
func (b RawHTMLBlock) DefaultKey() string { return "html" }
func (b RawHTMLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Raw HTML", Icon: "code-2", Description: "Dangerous: raw HTML, admin only", Category: "Advanced"}
}
func (b RawHTMLBlock) Validate() error { return nil }
func (b RawHTMLBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(rawHTMLPolicy.Sanitize(b.HTML)), nil
}
func (b RawHTMLBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form danger">` +
		`<p class="hint">Dangerous: HTML is stored as written and sanitized on render.</p>` +
		`<label>HTML <textarea name="html" rows="6" spellcheck="false"></textarea></label></div>`)
}

// ---------------------------------------------------------------------------
// Block quote
// ---------------------------------------------------------------------------

// BlockQuoteBlock renders a blockquote with optional citation (content +
// citation).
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
		return errors.New("quote content is required")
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
func (b BlockQuoteBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<label>Content <textarea name="content" rows="3"></textarea></label>` +
		`<label>Citation <input type="text" name="citation"></label></div>`)
}

// ---------------------------------------------------------------------------
// Choice blocks (configurable, registered by name)
// ---------------------------------------------------------------------------

// ChoiceOption is one selectable value of a choice block.
type ChoiceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type choiceInstance struct {
	TypeID  string         `json:"-"`
	Options []ChoiceOption `json:"-"`
	Value   string         `json:"value"`
}

func (c *choiceInstance) Type() string { return c.TypeID }
func (c *choiceInstance) DefaultKey() string { return "value" }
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
	return fmt.Errorf("value %q is not one of the choices", c.Value)
}
func (c *choiceInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	for _, o := range c.Options {
		if o.Value == c.Value {
			return template.HTML(html.EscapeString(o.Label)), nil
		}
	}
	return "", nil
}
func (c *choiceInstance) AdminForm() templ.Component {
	var sb strings.Builder
	sb.WriteString(`<div class="block-form"><label>Value <select name="value">`)
	for _, o := range c.Options {
		fmt.Fprintf(&sb, `<option value="%s">%s</option>`, html.EscapeString(o.Value), html.EscapeString(o.Label))
	}
	sb.WriteString("</select></label></div>")
	return formFragment(sb.String())
}

// RegisterChoiceBlock registers a named ChoiceBlock
// under typeID with the given options. The returned block is the registered
// prototype.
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

func (c *multiChoiceInstance) Type() string { return c.TypeID }
func (c *multiChoiceInstance) DefaultKey() string { return "values" }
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
			return fmt.Errorf("value %q is not one of the choices", v)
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
func (c *multiChoiceInstance) AdminForm() templ.Component {
	var sb strings.Builder
	sb.WriteString(`<div class="block-form"><label>Values <select name="values" multiple>`)
	for _, o := range c.Options {
		fmt.Fprintf(&sb, `<option value="%s">%s</option>`, html.EscapeString(o.Value), html.EscapeString(o.Label))
	}
	sb.WriteString("</select></label></div>")
	return formFragment(sb.String())
}

// RegisterMultipleChoiceBlock registers a named MultipleChoiceBlock
// under typeID with the given options.
func RegisterMultipleChoiceBlock(typeID string, options ...ChoiceOption) streamfield.Block {
	inst := &multiChoiceInstance{TypeID: typeID, Options: options}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &multiChoiceInstance{TypeID: typeID, Options: options}
	})
	return inst
}

// ---------------------------------------------------------------------------
// Composition blocks (configurable, registered by name)
// ---------------------------------------------------------------------------

// StructField is one named field of a struct block.
type StructField struct {
	// Name is the JSON key of this field in the stored value.
	Name string
	// Block is the prototype defining the field's type and validation.
	Block streamfield.Block
	// Default pre-fills this field when a new block is added: a literal value
	// or a func() any that computes one (like snippet/setting Defaults); nil
	// means no default. Once saved, stored values always win.
	Default any
}

// resolveDefault returns the concrete default for d, or (nil, false) when d
// is absent. A func() any is called once per form description, so defaults
// can be computed (time.Now(), etc.) rather than fixed at registration.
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

// isChooserType reports whether a block type stores a reference to another
// record. Defaults must not point at records: a pre-filled chooser ID would
// silently select real data the author never chose.
func isChooserType(typeID string) bool {
	switch typeID {
	case "page_chooser", "document_chooser", "image_chooser":
		return true
	}
	return strings.HasPrefix(typeID, "snippet_ref.")
}

// defaultPayload converts a resolved default to the block's stored JSON
// shape: map values are already payloads and pass through; bare values are
// wrapped under the block's DefaultKey (Default: true becomes
// {"value": true}). Blocks without a single raw key must be given their full
// stored shape, which is what the map form is for.
func defaultPayload(b streamfield.Block, val any) any {
	if _, isPayload := val.(map[string]any); isPayload {
		return val
	}
	if key, ok := b.(streamfield.RawDefaulter); ok {
		return map[string]any{key.DefaultKey(): val}
	}
	return val
}

// checkStructDefaults validates declared field defaults so a wrong value or
// shape fails fast at registration. Each default is marshaled to JSON and
// unmarshaled into a fresh instance of the field's block, then validated —
// the same check the admin runs on save.
func checkStructDefaults(typeID string, fields []StructField) {
	for _, f := range fields {
		val, ok := resolveDefault(f.Default)
		if !ok {
			continue
		}
		if isChooserType(f.Block.Type()) {
			panic(fmt.Sprintf("streamfield: block %q field %q is a chooser; defaults must not point at records", typeID, f.Name))
		}
		val = defaultPayload(f.Block, val)
		raw, err := json.Marshal(val)
		if err != nil {
			panic(fmt.Sprintf("streamfield: block %q field %q Default does not marshal to JSON: %v", typeID, f.Name, err))
		}
		fresh, found := streamfield.LookupBlock(f.Block.Type())
		if !found {
			// Built-in blocks may be registered before RegisterAll runs (e.g.
			// package-level vars); allocate from the prototype's concrete type.
			t := reflect.TypeOf(f.Block)
			for t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			fresh = reflect.New(t).Interface().(streamfield.Block)
		}
		if err := json.Unmarshal(raw, fresh); err != nil {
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

func (s structInstance) MarshalJSON() ([]byte, error) {
	if s.vals == nil {
		s.vals = map[string]json.RawMessage{}
	}
	return json.Marshal(s.vals)
}

func (s *structInstance) Type() string { return s.typeID }
func (s *structInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(s.typeID), Icon: "braces", Description: "Named group of fields", Category: "Structure"}
}

// Validate checks each present field against its prototype's validation.
// Absent fields are treated as empty (optional); unknown keys are ignored for
// forward compatibility.
func (s *structInstance) Validate() error {
	for _, f := range s.fields {
		raw, ok := s.vals[f.Name]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		b, found := streamfield.LookupBlock(f.Block.Type())
		if !found {
			return fmt.Errorf("struct field %q: unknown block type %q", f.Name, f.Block.Type())
		}
		if err := json.Unmarshal(raw, b); err != nil {
			return fmt.Errorf("struct field %q: %w", f.Name, err)
		}
		if err := b.Validate(); err != nil {
			return fmt.Errorf("struct field %q: %w", f.Name, err)
		}
	}
	return nil
}

// RenderPublic renders nothing: struct blocks are data holders with no
// default renderer. Use them for structured content that
// templates or application code consume directly.
func (s *structInstance) RenderPublic(_ context.Context) (template.HTML, error) {
	return "", nil
}

func (s *structInstance) AdminForm() templ.Component {
	var sb strings.Builder
	sb.WriteString(`<div class="block-form struct-editor">`)
	for _, f := range s.fields {
		fmt.Fprintf(&sb, `<div class="field" data-field="%s" data-block-type="%s"></div>`,
			html.EscapeString(f.Name), html.EscapeString(f.Block.Type()))
	}
	sb.WriteString("</div>")
	return formFragment(sb.String())
}

// RegisterStructBlock registers a named StructBlock
// under typeID with the given fields. The field definitions are captured by
// the registration closure; only the field values are serialized. Declared
// field defaults are validated here, so a wrong value fails fast at
// registration.
func RegisterStructBlock(typeID string, fields ...StructField) streamfield.Block {
	inst := &structInstance{typeID: typeID, fields: fields}
	checkStructDefaults(typeID, fields)
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &structInstance{typeID: typeID, fields: fields}
	})
	return inst
}

// StreamBlock is an ordered list of blocks drawn from an allowed set.
// It is the recursive composition primitive: a stream block can
// contain other stream blocks.
type streamInstance struct {
	typeID  string
	allowed map[string]bool
	items   []streamfield.TypedBlock
}

func (s *streamInstance) UnmarshalJSON(data []byte) error {
	var wire struct {
		Items []streamfield.TypedBlock `json:"items"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		// Tolerate a bare array.
		var items []streamfield.TypedBlock
		if aerr := json.Unmarshal(data, &items); aerr != nil {
			return err
		}
		wire.Items = items
	}
	s.items = wire.Items
	return nil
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

// Validate checks that every item is an allowed type and passes its block's
// validation.
func (s *streamInstance) Validate() error {
	for i, item := range s.items {
		if !s.allowed[item.Type] {
			return fmt.Errorf("stream item %d: block type %q not allowed", i, item.Type)
		}
		b, err := item.Resolved()
		if err != nil {
			return err
		}
		if err := b.Validate(); err != nil {
			return fmt.Errorf("stream item %d (%s): %w", i, item.Type, err)
		}
	}
	return nil
}

// RenderPublic renders all items sequentially.
func (s *streamInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	var sb strings.Builder
	for i := range s.items {
		b, err := s.items[i].Resolved()
		if err != nil {
			return "", err
		}
		h, err := b.RenderPublic(ctx)
		if err != nil {
			return "", err
		}
		sb.WriteString(string(h))
	}
	return template.HTML(sb.String()), nil
}

func (s *streamInstance) AdminForm() templ.Component {
	return formFragment(`<div class="block-form stream-editor"><div class="nested-stream"></div></div>`)
}

// RegisterStreamBlock registers a named StreamBlock
// under typeID allowing the given block prototypes. The allowed set is
// captured by the registration closure; only the items are serialized.
func RegisterStreamBlock(typeID string, allowed ...streamfield.Block) streamfield.Block {
	am := make(map[string]bool, len(allowed))
	for _, b := range allowed {
		am[b.Type()] = true
	}
	inst := &streamInstance{typeID: typeID, allowed: am}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &streamInstance{typeID: typeID, allowed: am}
	})
	return inst
}

// ---------------------------------------------------------------------------
// Chooser blocks
// ---------------------------------------------------------------------------

// PageChooserBlock references a page by ID. The
// public URL is resolved through the context PageResolver installed by the
// serving layer.
type PageChooserBlock struct {
	PageID uint `json:"page_id"`
}

func (b PageChooserBlock) Type() string { return "page_chooser" }
func (b PageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Page Chooser", Icon: "link", Description: "Link to a page", Category: "Chooser"}
}
func (b PageChooserBlock) Validate() error { return nil }
func (b PageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.PageID == 0 {
		return "", nil
	}
	resolver := streamfield.PageResolverFrom(ctx)
	if resolver == nil {
		return "", errors.New("page chooser requires a page resolver in the render context")
	}
	href, err := resolver(ctx, b.PageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">View page</a>`, html.EscapeString(href))), nil
}
func (b PageChooserBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<button type="button" class="page-chooser" data-block-page-id="">Choose page…</button>` +
		`<input type="hidden" name="page_id" value=""></div>`)
}

// DocumentChooserBlock references a media library document by ID.
// The public URL is resolved through the context
// DocumentResolver.
type DocumentChooserBlock struct {
	DocumentID uint `json:"document_id"`
}

func (b DocumentChooserBlock) Type() string { return "document_chooser" }
func (b DocumentChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Document Chooser", Icon: "file", Description: "Downloadable document", Category: "Chooser"}
}
func (b DocumentChooserBlock) Validate() error { return nil }
func (b DocumentChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.DocumentID == 0 {
		return "", nil
	}
	resolver := streamfield.DocumentResolverFrom(ctx)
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
func (b DocumentChooserBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<button type="button" class="document-chooser" data-block-document-id="">Choose document…</button>` +
		`<input type="hidden" name="document_id" value=""></div>`)
}

// ImageChooserBlock references a media library image by ID.
// The public URL is resolved through the context
// MediaResolver.
type ImageChooserBlock struct {
	ImageID uint `json:"image_id"`
}

func (b ImageChooserBlock) Type() string { return "image_chooser" }
func (b ImageChooserBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Image Chooser", Icon: "image", Description: "Image from the media library", Category: "Chooser"}
}
func (b ImageChooserBlock) Validate() error { return nil }
func (b ImageChooserBlock) RenderPublic(ctx context.Context) (template.HTML, error) {
	if b.ImageID == 0 {
		return "", nil
	}
	resolver := streamfield.MediaResolverFrom(ctx)
	if resolver == nil {
		return "", errors.New("image chooser requires a media resolver in the render context")
	}
	src, alt, err := resolver(ctx, b.ImageID)
	if err != nil {
		return "", err
	}
	return template.HTML(fmt.Sprintf(`<img src="%s" alt="%s">`, html.EscapeString(src), html.EscapeString(alt))), nil
}
func (b ImageChooserBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<button type="button" class="media-chooser" data-block-image-id="">Choose image…</button>` +
		`<input type="hidden" name="image_id" value=""></div>`)
}

// SnippetRefBlock references exactly one snippet type: the table is fixed at
// registration time, the same way snippet.Ref[T] fixes it at compile time.
// The stored value keeps the {snippet_type, snippet_id} shape so public
// rendering and existing streams are unaffected; validation pins the type to
// the registered table and requires a non-zero ID. Public rendering delegates
// to the context SnippetRenderer.
type snippetRefInstance struct {
	TypeID      string `json:"-"`
	Table       string `json:"-"`
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
}

func (c *snippetRefInstance) Type() string        { return c.TypeID }
func (c *snippetRefInstance) DefaultKey() string  { return "snippet_id" }
func (c *snippetRefInstance) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: humanize(c.TypeID), Icon: "boxes", Description: "Reference to one snippet of the registered type", Category: "Chooser"}
}
func (c *snippetRefInstance) Validate() error {
	if c.SnippetType != c.Table {
		return fmt.Errorf("snippet type must be %q", c.Table)
	}
	if c.SnippetID == 0 {
		return errors.New("a snippet reference is required")
	}
	return nil
}
func (c *snippetRefInstance) RenderPublic(ctx context.Context) (template.HTML, error) {
	renderer := streamfield.SnippetRendererFrom(ctx)
	if renderer == nil {
		return "", errors.New("snippet ref requires a snippet renderer in the render context")
	}
	return renderer(ctx, c.SnippetType, c.SnippetID)
}
func (c *snippetRefInstance) AdminForm() templ.Component {
	return formFragment(`<div class="block-form">` +
		`<button type="button" class="snippet-chooser" data-block-snippet-id="">Choose snippet…</button>` +
		`<input type="hidden" name="snippet_type" value=""><input type="hidden" name="snippet_id" value=""></div>`)
}

// RegisterSnippetRefBlock registers a named snippet reference block pinned to
// one snippet type (the block-level equivalent of snippet.Ref[T]). The table
// comes from the proto model's TableName(); the returned block is the
// registered prototype.
func RegisterSnippetRefBlock(typeID string, proto snippet.SnippetInterface) streamfield.Block {
	table := proto.TableName()
	inst := &snippetRefInstance{TypeID: typeID, Table: table}
	streamfield.RegisterNamed(typeID, inst, func() streamfield.Block {
		return &snippetRefInstance{TypeID: typeID, Table: table}
	})
	return inst
}

// EmbedBlock embeds third-party media by URL. Known
// embeddable hosts (YouTube, Vimeo) render as iframes; everything else
// renders as a plain link.
type EmbedBlock struct {
	URL string `json:"url"`
}

func (b EmbedBlock) Type() string { return "embed" }
func (b EmbedBlock) DefaultKey() string { return "url" }
func (b EmbedBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Embed", Icon: "video", Description: "Embedded video or media", Category: "Media"}
}
func (b EmbedBlock) Validate() error {
	if b.URL == "" {
		return errors.New("embed URL is required")
	}
	if !validURL(b.URL) {
		return fmt.Errorf("invalid embed URL %q", b.URL)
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

func (b EmbedBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if src, ok := embedSrc(b.URL); ok {
		return template.HTML(fmt.Sprintf(
			`<iframe class="embed" src="%s" width="560" height="315" frameborder="0" allowfullscreen></iframe>`,
			html.EscapeString(src))), nil
	}
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.URL), html.EscapeString(b.URL))), nil
}
func (b EmbedBlock) AdminForm() templ.Component {
	return formFragment(`<div class="block-form"><label>URL <input type="url" name="url"></label></div>`)
}

// ---------------------------------------------------------------------------
// shared validation helper
// ---------------------------------------------------------------------------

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
