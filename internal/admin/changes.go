package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"gotail.org/core/rbac"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/versioning"
	"gotail.org/internal/formfield"
)

// change is one difference between two versions, in the words of the edit form.
type change struct {
	Label  string `json:"label"`  // of the field, and of the block: "Body › Quote"
	Status string `json:"status"` // added, removed, changed or reordered
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
}

// changes compares two contents, in the order of the form's fields.
func (s *Server) changes(r *http.Request, fields []FieldView, old, new map[string]any) []change {
	at := map[string]int{}
	for i, f := range fields {
		at[f.Name] = i + 1
	}
	diffs := versioning.Diff(old, new)
	slices.SortStableFunc(diffs, func(a, b versioning.FieldDiff) int {
		return cmp.Compare(cmp.Or(at[a.Field], len(fields)+1), cmp.Or(at[b.Field], len(fields)+1))
	})
	out := []change{}
	words := wording{s, r, map[string]string{}}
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
		if d.Block != "" || d.Status == versioning.DiffChanged || d.Status == versioning.DiffReordered || c.Old != c.New {
			out = append(out, c)
		}
	}
	return out
}

// viewOf describes a form field the way a block is described.
func viewOf(f FieldView) streamfield.BlockView {
	view := streamfield.BlockView{Kind: f.Kind, Allowed: f.AllowedBlocks}
	switch f.Kind {
	case "select", "multi_choice":
		if f.Kind == "select" {
			view.Kind = "choice"
		}
		for _, o := range f.Options {
			view.Options = append(view.Options, streamfield.BlockOption{Value: o.Value, Label: o.Label})
		}
	case "page", "image", "document", "snippet":
		view.Kind += "_chooser"
		view.SnippetTypes = []string{f.SnippetTable}
	case "list":
		view.Of = f.Of + "_chooser"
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
	r      *http.Request
	titles map[string]string
}

// of leaves a value as it is stored when it does not fit view: the field has changed its type.
func (w wording) of(view streamfield.BlockView, v any) string {
	text, isText := v.(string)
	obj, isObj := v.(map[string]any)
	list, isList := v.([]any)
	if v == nil || v == "" {
		return ""
	}
	switch view.Kind {
	case "checkbox":
		if on, err := strconv.ParseBool(fmt.Sprint(v)); err == nil && on {
			return "Yes"
		} else if err == nil {
			return "No"
		}
	case "choice":
		if !isObj && !isList {
			return choiceLabel(view.Options, v)
		}
	case "multi_choice":
		if isObj {
			list, isList = obj["values"].([]any)
		} else if isText { // of a field
			isList = json.Unmarshal([]byte(text), &list) == nil
		}
		if !isList {
			break
		}
		var labels []string
		for _, value := range list {
			labels = append(labels, choiceLabel(view.Options, value))
		}
		return strings.Join(labels, ", ")
	case "list":
		if isText { // of a field
			isList = json.Unmarshal([]byte(text), &list) == nil
		}
		if !isList {
			break
		}
		one := view
		one.Kind = view.Of
		var names []string
		for _, value := range list {
			names = append(names, w.of(one, value))
		}
		return strings.Join(names, ", ")
	case "rich_text":
		if isText {
			return w.richText(text)
		}
	case "datetime":
		if day, clock, isTime := strings.Cut(text, "T"); isTime && len(day) == len(time.DateOnly) {
			return day + " " + clock
		}
	case "page_chooser", "image_chooser", "document_chooser":
		if title, isID := w.title(view.Kind, v); isID {
			return title
		}
	case "snippet_chooser":
		kind, id := strings.Join(view.SnippetTypes, ""), v
		if isObj {
			kind, id = fmt.Sprint(obj["snippet_type"]), obj["snippet_id"]
		}
		if title, isID := w.title(kind, id); isID {
			return title
		}
	case "struct":
		if !isObj {
			break
		}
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
		if isObj {
			list, isList = obj["items"].([]any)
		}
		if !isList {
			break
		}
		var lines []string
		for _, it := range list {
			item, _ := it.(map[string]any)
			inner := blockOf(view.Allowed, fmt.Sprint(item["type"]))
			lines = append(lines, inner.Label+": "+w.of(inner, item["value"]))
		}
		return strings.Join(lines, "\n")
	}
	return raw(v)
}

func raw(v any) string {
	if text, isText := v.(string); isText {
		return text
	}
	var out strings.Builder
	plain := json.NewEncoder(&out)
	plain.SetEscapeHTML(false) // people read it
	_ = plain.Encode(v)
	return strings.TrimSpace(out.String())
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
func (w wording) title(kind string, v any) (title string, isID bool) {
	id := parseID(fmt.Sprint(v))
	if id == 0 {
		return "", fmt.Sprint(v) == "0"
	}
	perm := rbac.PermSnippetView
	switch kind {
	case "page_chooser":
		perm = rbac.PermPageView
	case "image_chooser", "document_chooser":
		perm = rbac.PermMediaView
	}
	if !w.s.can(w.r, perm) {
		return fmt.Sprintf("#%d", id), true
	}
	key := fmt.Sprint(kind, id)
	if _, known := w.titles[key]; !known {
		title, err := w.find(kind, id)
		if err != nil {
			title = "no longer there"
		}
		w.titles[key] = fmt.Sprintf("%s (#%d)", title, id)
	}
	return w.titles[key], true
}

func (w wording) find(kind string, id uint) (string, error) {
	ctx := w.r.Context()
	switch kind {
	case "page_chooser":
		p, err := w.s.Pages.GetPage(ctx, id)
		if err != nil {
			return "", err
		}
		return p.Title, nil
	case "image_chooser":
		image, err := w.s.Media.GetImage(ctx, id)
		if err != nil {
			return "", err
		}
		return image.Title, nil
	case "document_chooser":
		document, err := w.s.Media.GetDocument(ctx, id)
		if err != nil {
			return "", err
		}
		return document.Title, nil
	}
	reg, ok := snippet.LookupSnippet(kind)
	if !ok {
		return "", fmt.Errorf("unknown snippet type %q", kind)
	}
	inst, err := w.s.snippetInstance(ctx, reg, id)
	if err != nil {
		return "", err
	}
	return snippetTitle(reg, inst), nil
}

// asStored leaves the references in a text, so that it can say what they refer to.
var asStored = streamfield.Resolvers{
	Page:     func(_ context.Context, id uint) (string, string, error) { return fmt.Sprint("page:", id), "", nil },
	Document: func(_ context.Context, id uint) (string, string, error) { return fmt.Sprint("document:", id), "", nil },
	Media: func(_ context.Context, id uint, _ string) (streamfield.Rendition, error) {
		return streamfield.Rendition{URL: fmt.Sprint("image:", id)}, nil
	},
}

// richText is what a text shows, a line per paragraph, with where its links lead.
func (w wording) richText(stored string) string {
	source, err := richtext.HTML(streamfield.WithResolvers(context.Background(), asStored), stored)
	if err != nil {
		return stored
	}
	nameOf := func(address string) string {
		if kind, id, rest, ok := richtext.Reference(address); ok {
			title, _ := w.title(kind+"_chooser", id)
			return title + rest
		}
		return address
	}
	var out strings.Builder
	var links []string
	inCell := false
	tokens := html.NewTokenizer(strings.NewReader(string(source)))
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
				out.WriteString(" (" + nameOf(href) + ")")
			}
			links = links[:len(links)-1]
		case tok.Data == "img":
			out.WriteString(" [" + cmp.Or(attr["alt"], nameOf(attr["src"])) + "] ")
		case tok.Data == "td" || tok.Data == "th":
			if inCell = tok.Type == html.StartTagToken; !inCell {
				out.WriteString(" | ")
			}
		case tok.Data == "li" && tok.Type == html.StartTagToken:
			out.WriteString("\n• ")
		case slices.Contains(ownLine, tok.Data) && inCell:
			out.WriteString(" ")
		case slices.Contains(ownLine, tok.Data):
			out.WriteString("\n")
		}
	}
	var lines []string
	for line := range strings.SplitSeq(out.String(), "\n") {
		if line = strings.TrimSuffix(strings.Join(strings.Fields(line), " "), " |"); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

var ownLine = []string{"p", "br", "li", "ul", "ol", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "div", "pre", "hr", "tr", "table", "figure", "figcaption"}
