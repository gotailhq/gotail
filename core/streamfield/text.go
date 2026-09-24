package streamfield

import (
	"encoding/json"
	"strings"
)

// Text returns the words a stream holds, for search indexing.
//
// It walks the stored blocks rather than their rendered HTML: rendering needs
// the process-wide resolvers (media, documents, pages, snippets) and a request,
// and a search index must not depend on either. What that means in practice is
// that a block contributes the text an editor typed — a rich text block its
// words with the markup stripped, a struct or stream block the text of its
// nested blocks — and that a chooser contributes nothing, because its value is
// an id and the object it points at is indexed in its own right.
//
// The name and the behaviour match rictext.RichText, so the search indexer can
// ask any field the same question.
func (s Schema[T]) Text() string {
	var b strings.Builder
	for _, item := range s.Items {
		writeBlockText(&b, item.Value)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// writeBlockText appends the text inside a stored block payload, whatever shape
// it has, skipping the keys that hold an id, a type marker or a flag.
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
		// A single-value block stores its bare value, so a string here is
		// content: it is also, unavoidably, the shape a type marker would take
		// if one were nested, which is why the keys are filtered below rather
		// than the values here.
		b.WriteString(" ")
		b.WriteString(stripMarkup(val))
	case []any:
		for _, item := range val {
			writeValueText(b, item)
		}
	case map[string]any:
		// A nested item carries its type under "type"; an id under "image_id",
		// "page_id" and friends.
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

// skipKey reports whether a stored key holds something that is not text: an id,
// a type marker, or a URL.
//
// Several keys are dropped that a reader might expect to match. A chooser's
// value is an id, and the object it names is indexed on its own; a URL or a
// provider name would match on a host; and a regex pattern is a rule, not
// content. What is left is what an editor typed.
func skipKey(key string) bool {
	if key == "type" || key == "id" || strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_ids") {
		return true
	}
	switch key {
	case "url", "provider", "pattern":
		return true
	}
	return false
}

// stripMarkup turns a stored HTML fragment into its words. It is deliberately
// crude: the index is a bag of words, so all that matters is that every word a
// reader sees survives and no tag does.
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
