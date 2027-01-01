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
	var b tidy.Builder
	allowed := s.AllowedBlocks()
	items, _ := s.items()
	size := 0
	for _, item := range items {
		size += len(item.Value)
	}
	b.Grow(size)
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
	return b.String()
}

func writeWords(b *tidy.Builder, view BlockView, v any) {
	fields, isStruct := v.(map[string]any)
	switch {
	case view.Kind == "choice" || view.Kind == "multi_choice":
	case view.Kind == "struct" && isStruct:
		for _, f := range view.Fields {
			if !f.NoSearch {
				writeWords(b, f.Block, fields[f.Name])
			}
		}
	default:
		writeValueText(b, view, v)
	}
}

func writeValueText(b *tidy.Builder, view BlockView, v any) {
	switch val := v.(type) {
	case string:
		if view.Words != nil {
			val = view.Words(val)
		}
		b.Space()
		b.WriteString(val)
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
	if !strings.ContainsAny(markup, "<&") {
		return tidy.Text(markup)
	}
	var b tidy.Builder
	b.Grow(len(markup))
	isHidden := false
	tokens := html.NewTokenizer(strings.NewReader(markup))
	for {
		switch kind := tokens.Next(); {
		case kind == html.ErrorToken:
			return b.String()
		case kind == html.TextToken && !isHidden:
			b.WriteBytes(tokens.Text())
		case kind != html.TextToken && kind != html.CommentToken:
			tag, _ := tokens.TagName()
			isHidden = kind == html.StartTagToken && hidden[string(tag)]
			if !inline[string(tag)] {
				b.Space()
			}
		}
	}
}

// hidden are the elements with a text in them that a browser does not show.
var hidden = map[string]bool{"script": true, "style": true, "iframe": true, "noembed": true, "noframes": true, "noscript": true, "object": true, "title": true}

// inline are the elements that can stand in the middle of a word.
var inline = map[string]bool{
	"a": true, "abbr": true, "b": true, "bdi": true, "bdo": true, "big": true, "cite": true, "code": true, "data": true, "del": true, "dfn": true, "em": true,
	"font": true, "i": true, "ins": true, "kbd": true, "label": true, "mark": true, "q": true, "s": true, "samp": true, "small": true, "span": true,
	"strike": true, "strong": true, "sub": true, "sup": true, "time": true, "tt": true, "u": true, "var": true, "wbr": true,
}
