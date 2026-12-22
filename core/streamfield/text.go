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
		writeBlockText(&b, item.Value)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// writeBlockText appends the text inside a stored block payload.
func writeBlockText(b *strings.Builder, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return
	}
	writeValueText(b, v)
}

func writeValueText(b *strings.Builder, v any) {
	switch val := v.(type) {
	case string:
		b.WriteString(" ")
		b.WriteString(stripMarkup(val))
	case []any:
		for _, item := range val {
			writeValueText(b, item)
		}
	case map[string]any:
		// A nested item holds its type under "type" and its content under "value".
		if _, isItem := val["type"]; isItem {
			if inner, ok := val["value"]; ok {
				writeValueText(b, inner)
				return
			}
		}
		for key, inner := range val {
			if skipKey(key) {
				continue
			}
			writeValueText(b, inner)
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
