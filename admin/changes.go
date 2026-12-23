package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/formfield"
)

// change is one difference between two versions, in the words of the edit form.
type change struct {
	Label  string `json:"label"`  // of the field, and of the block: "Body › Quote"
	Status string `json:"status"` // added, removed, changed or reordered
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
}

// changes compares two contents, in the order of the form's fields.
func (s *Server) changes(ctx context.Context, fields []FieldView, old, new map[string]any) []change {
	at := map[string]int{}
	for i, f := range fields {
		at[f.Name] = i + 1
	}
	diffs := versioning.Diff(old, new)
	slices.SortStableFunc(diffs, func(a, b versioning.FieldDiff) int {
		return cmp.Compare(cmp.Or(at[a.Field], len(fields)+1), cmp.Or(at[b.Field], len(fields)+1))
	})
	out := []change{}
	words := wording{s, ctx, map[string]string{}}
	for _, d := range diffs {
		label, view := formfield.Words(d.Field), streamfield.BlockView{}
		if i := at[d.Field]; i > 0 {
			label, view = fields[i-1].Label, viewOf(fields[i-1])
		}
		if d.Block != "" {
			view = blockOf(view.Allowed, d.Block)
			label += " › " + view.Label
		}
		c := change{Label: label, Status: d.Status, Old: words.of(view, d.Old), New: words.of(view, d.New)}
		if d.Status == versioning.DiffChanged || d.Status == versioning.DiffReordered || c.Old != c.New {
			out = append(out, c)
		}
	}
	return out
}

// viewOf describes a form field the way a block is described.
func viewOf(f FieldView) streamfield.BlockView {
	view := streamfield.BlockView{Kind: f.Kind, Allowed: f.AllowedBlocks}
	switch f.Kind {
	case "select":
		view.Kind = "choice"
		for _, o := range f.Options {
			view.Options = append(view.Options, streamfield.BlockOption{Value: o.Value, Label: o.Label})
		}
	case "page", "image", "document", "snippet":
		view.Kind += "_chooser"
		view.SnippetTypes = []string{f.SnippetTable}
	}
	return view
}

func blockOf(allowed []streamfield.BlockView, typ string) streamfield.BlockView {
	for _, view := range allowed {
		if view.Type == typ {
			return view
		}
	}
	return streamfield.BlockView{Type: typ, Label: typ}
}

// wording puts stored values into words. It looks up every title once.
type wording struct {
	s      *Server
	ctx    context.Context
	titles map[string]string
}

func (w wording) of(view streamfield.BlockView, v any) string {
	obj, _ := v.(map[string]any)
	if v == nil || v == "" {
		return ""
	}
	switch view.Kind {
	case "checkbox":
		if v == true || ticked(fmt.Sprint(v)) {
			return "Yes"
		}
		return "No"
	case "choice":
		return choiceLabel(view.Options, v)
	case "multi_choice":
		var labels []string
		chosen, isList := v.([]any)
		if !isList {
			chosen, _ = obj["values"].([]any)
		}
		for _, value := range chosen {
			labels = append(labels, choiceLabel(view.Options, value))
		}
		return strings.Join(labels, ", ")
	case "rich_text":
		return htmlLines(fmt.Sprint(v))
	case "datetime":
		return strings.Replace(fmt.Sprint(v), "T", " ", 1)
	case "page_chooser", "image_chooser", "document_chooser":
		return w.title(view.Kind, v)
	case "snippet_chooser":
		if obj != nil {
			return w.title(fmt.Sprint(obj["snippet_type"]), obj["snippet_id"])
		}
		return w.title(strings.Join(view.SnippetTypes, ""), v)
	case "struct":
		var lines []string
		for _, f := range view.Fields {
			inner := f.Block
			if f.Kind != "" {
				inner = streamfield.BlockView{Kind: f.Kind}
			}
			if text := w.of(inner, obj[f.Name]); text != "" {
				lines = append(lines, f.Label+": "+text)
			}
		}
		return strings.Join(lines, "\n")
	case "stream":
		items, isList := v.([]any)
		if !isList {
			items, _ = obj["items"].([]any)
		}
		var lines []string
		for _, it := range items {
			item, _ := it.(map[string]any)
			inner := blockOf(view.Allowed, fmt.Sprint(item["type"]))
			lines = append(lines, inner.Label+": "+w.of(inner, item["value"]))
		}
		return strings.Join(lines, "\n")
	}
	if text, isText := v.(string); isText {
		return text
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func choiceLabel(options []streamfield.BlockOption, v any) string {
	for _, o := range options {
		if o.Value == fmt.Sprint(v) {
			return o.Label
		}
	}
	return fmt.Sprint(v)
}

// title names what an id refers to. kind is that of the chooser, or the table of a snippet.
func (w wording) title(kind string, v any) string {
	number, _ := v.(float64)
	id := cmp.Or(uint(number), parseID(fmt.Sprint(v)))
	if id == 0 {
		return ""
	}
	key := fmt.Sprint(kind, id)
	if _, known := w.titles[key]; !known {
		title, err := w.find(kind, id)
		if err != nil {
			title = "no longer there"
		}
		w.titles[key] = fmt.Sprintf("%s (#%d)", title, id)
	}
	return w.titles[key]
}

func (w wording) find(kind string, id uint) (string, error) {
	switch kind {
	case "page_chooser":
		p, err := w.s.pages.GetPage(w.ctx, id)
		if err != nil {
			return "", err
		}
		return p.Title, nil
	case "image_chooser":
		image, err := w.s.mediaStore.GetImage(w.ctx, id)
		if err != nil {
			return "", err
		}
		return image.Title, nil
	case "document_chooser":
		document, err := w.s.mediaStore.GetDocument(w.ctx, id)
		if err != nil {
			return "", err
		}
		return document.Title, nil
	}
	reg, ok := snippet.LookupSnippet(kind)
	if !ok {
		return "", fmt.Errorf("unknown snippet type %q", kind)
	}
	inst, err := w.s.snippetInstance(w.ctx, reg, id)
	if err != nil {
		return "", err
	}
	return snippetTitle(reg, inst), nil
}

// htmlLines is the text that HTML shows, a line per paragraph, with where its links lead.
func htmlLines(source string) string {
	var out strings.Builder
	var links []string
	tokens := html.NewTokenizer(strings.NewReader(source))
	for tokens.Next() != html.ErrorToken {
		tok := tokens.Token()
		attr := map[string]string{}
		for _, a := range tok.Attr {
			attr[a.Key] = a.Val
		}
		switch {
		case tok.Type == html.TextToken:
			out.WriteString(strings.NewReplacer("\n", " ", "\r", " ").Replace(tok.Data))
		case tok.Data == "a" && tok.Type == html.StartTagToken:
			links = append(links, attr["href"])
		case tok.Data == "a" && len(links) > 0:
			if href := links[len(links)-1]; href != "" {
				out.WriteString(" (" + href + ")")
			}
			links = links[:len(links)-1]
		case tok.Data == "img":
			out.WriteString(" [" + cmp.Or(attr["alt"], attr["src"]) + "] ")
		case tok.Data == "li" && tok.Type == html.StartTagToken:
			out.WriteString("\n• ")
		case slices.Contains(ownLine, tok.Data):
			out.WriteString("\n")
		}
	}
	var lines []string
	for line := range strings.SplitSeq(out.String(), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

var ownLine = []string{"p", "br", "li", "ul", "ol", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "div", "pre", "hr", "tr", "table", "figure", "figcaption"}
