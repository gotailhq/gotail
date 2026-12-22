package streamfield

import (
	"encoding/json"
	"strings"
)

// Text returns the words a stream holds, for search indexing. It reads the stored
// blocks and not the rendered HTML, which would need the resolvers.
func (s Schema[T]) Text() string {
	var b strings.Builder
	for _, item := range s.Items {
		var value any
		if err := json.Unmarshal(item.Value, &value); err != nil {
			continue
		}
		var view BlockView
		if block, ok := blockOf(s.allowedBlocks(), item.Type); ok {
			view = DescribeBlock(block)
		}
		writeWords(&b, view, value)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// writeWords appends the words of a value. The stored value of a choice is none.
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
		b.WriteString(" ")
		b.WriteString(stripMarkup(val))
	case []any:
		for _, item := range val {
			writeValueText(b, view, item)
		}
	case map[string]any:
		// A nested item holds its type under "type" and its content under "value".
		if _, isItem := val["type"]; isItem {
			if inner, ok := val["value"]; ok {
				var nested BlockView
				for _, allowed := range view.Allowed {
					if allowed.Type == val["type"] {
						nested = allowed
					}
				}
				writeWords(b, nested, inner)
				return
			}
		}
		for key, inner := range val {
			if skipKey(key) {
				continue
			}
			writeValueText(b, view, inner)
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

// stripMarkup removes the tags from an HTML fragment.
func stripMarkup(s string) string {
	if !strings.ContainsAny(s, "<>") {
		return s
	}
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
			b.WriteRune(' ')
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}
