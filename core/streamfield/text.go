package streamfield

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"gotail.org/internal/tidy"
)

// gone is the view of a block whose type is no longer there: its texts may be HTML.
var gone = BlockView{Words: MarkupWords}

// Text returns the words a stream holds, for search indexing. It reads the stored
// blocks and not the rendered HTML, which would need the resolvers.
func (s Schema[T]) Text() string {
	var b strings.Builder
	allowed := s.AllowedBlocks()
	items, _ := s.items()
	for _, item := range items {
		var value any
		if err := json.Unmarshal(item.Value, &value); err != nil {
			continue
		}
		view := gone
		if block, ok := blockOf(allowed, item.Type); ok {
			view = DescribeBlock(block)
		}
		writeWords(&b, view, value)
	}
	return tidy.Text(b.String())
}

func writeWords(b *strings.Builder, view BlockView, v any) {
	fields, isStruct := v.(map[string]any)
	switch {
	case view.Kind == "choice" || view.Kind == "multi_choice":
	case view.Kind == "struct" && isStruct:
		for _, f := range view.Fields {
			writeWords(b, f.Block, fields[f.Name])
		}
	default:
		writeValueText(b, view, v)
	}
}

func writeValueText(b *strings.Builder, view BlockView, v any) {
	switch val := v.(type) {
	case string:
		if view.Words != nil {
			val = view.Words(val)
		}
		b.WriteString(" " + val)
	case []any:
		for _, item := range val {
			writeValueText(b, view, item)
		}
	case map[string]any:
		// A nested item holds its type under "type" and its content under "value".
		if _, isItem := val["type"]; isItem {
			if inner, ok := val["value"]; ok {
				nested := gone
				for _, allowed := range view.Allowed {
					if allowed.Type == val["type"] {
						nested = allowed
					}
				}
				writeWords(b, nested, inner)
				return
			}
		}
		for _, key := range slices.Sorted(maps.Keys(val)) { // or the words would have another order each time
			if !skipKey(key) {
				writeValueText(b, view, val[key])
			}
		}
	}
}

// skipKey reports whether a stored key holds something that is not text.
func skipKey(key string) bool {
	if key == "type" || key == "id" || strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_ids") {
		return true
	}
	switch key {
	case "url", "provider", "pattern", "snippet_type":
		return true
	}
	return false
}

// MarkupWords returns the words that a browser shows for HTML.
func MarkupWords(markup string) string {
	var b strings.Builder
	isHidden := false
	tokens := html.NewTokenizer(strings.NewReader(markup))
	for {
		switch kind := tokens.Next(); {
		case kind == html.ErrorToken:
			return tidy.Text(b.String())
		case kind == html.TextToken && !isHidden:
			b.Write(tokens.Text())
		case kind != html.TextToken:
			tag, _ := tokens.TagName()
			isHidden = kind == html.StartTagToken && hidden[string(tag)]
			if !inline[string(tag)] {
				b.WriteByte(' ')
			}
		}
	}
}

// hidden are the elements with a text in them that a browser does not show.
var hidden = map[string]bool{"script": true, "style": true, "iframe": true, "noembed": true, "noframes": true, "noscript": true, "object": true, "title": true}

var inline = map[string]bool{"a": true, "b": true, "code": true, "em": true, "i": true, "s": true, "span": true, "strong": true, "sub": true, "sup": true, "u": true}
