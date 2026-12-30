package blocks

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"gotail.org/core/streamfield"
)

const defaultCharMaxLength = 200

// CharBlock is a short string field. MaxLength 0 means the default of 200 characters.
type CharBlock struct {
	Value     string `json:"value"`
	MaxLength int    `json:"max_length,omitempty"`
}

func (b CharBlock) Type() string      { return "char" }
func (b CharBlock) ScalarKey() string { return "value" }

// String is for a template that has the block in a field: {{.Shop}}.
func (b CharBlock) String() string { return b.Value }

func (b CharBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Short text", Icon: "text", Description: "One line", Category: "Text"}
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

// TemplateData gives a template the value alone: {{.}} is a text, a number, a Moment.
func (b CharBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b CharBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "text")
	v.MaxLength = b.limit()
	return v
}

type TextBlock struct {
	Value string `json:"value"`
}

func (b TextBlock) Type() string      { return "text" }
func (b TextBlock) ScalarKey() string { return "value" }
func (b TextBlock) String() string    { return b.Value }

func (b TextBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Plain text", Icon: "align-left", Description: "Several lines, no formatting", Category: "Text"}
}

func (b TextBlock) Validate() error { return nil }

func (b TextBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b TextBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b TextBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "textarea")
}

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

type EmailBlock struct {
	Value string `json:"value"`
}

func (b EmailBlock) Type() string      { return "email" }
func (b EmailBlock) ScalarKey() string { return "value" }
func (b EmailBlock) String() string    { return b.Value }

func (b EmailBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Email", Icon: "at", Description: "An email address", Category: "Links"}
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

func (b EmailBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b EmailBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "email")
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
func (b RegexBlock) String() string    { return b.Value }

func (b RegexBlock) Meta() streamfield.BlockMeta {
	meta := streamfield.BlockMeta{Label: humanize(b.Type()), Icon: "bracket", Description: b.Hint, Category: "Values"}
	if meta.Description == "" {
		meta.Description = "Text of a certain form"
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

func (b RegexBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	return template.HTML(html.EscapeString(b.Value)), nil
}

func (b RegexBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b RegexBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "regex")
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
	return streamfield.RegisterBlock(block)
}

// URLBlock is an http(s) URL or a path that starts with "/".
type URLBlock struct {
	Value string `json:"value"`
}

func (b URLBlock) Type() string      { return "url" }
func (b URLBlock) ScalarKey() string { return "value" }
func (b URLBlock) String() string    { return b.Value }

func (b URLBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Web address", Icon: "link", Description: "A link to another website", Category: "Links"}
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
	if b.Value == "" {
		return "", nil
	}
	if !validURL(b.Value) {
		return template.HTML(html.EscapeString(b.Value)), nil
	}
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.Value), html.EscapeString(b.Value))), nil
}

func (b URLBlock) TemplateData(context.Context) (any, error) { return b.Value, nil }

func (b URLBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "url")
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

func notURL(value string) error {
	return fmt.Errorf("“%s” is not a URL such as https://example.com or a path such as /news", value)
}

// BlockQuoteBlock renders a quote with an optional citation.
type BlockQuoteBlock struct {
	Content  string `json:"content"`
	Citation string `json:"citation"`
}

func (b BlockQuoteBlock) Type() string { return "block_quote" }

func (b BlockQuoteBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Quote", Icon: "quote", Description: "What somebody said, and who", Category: "Text"}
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

func (b BlockQuoteBlock) Describe() streamfield.BlockView {
	v := streamfield.ViewOf(b, "struct")
	v.Fields = []streamfield.BlockField{
		{Name: "content", Label: "Content", Kind: "textarea"},
		{Name: "citation", Label: "Citation", Kind: "text"},
	}
	return v
}
