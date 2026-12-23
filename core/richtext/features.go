package richtext

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotailhq/gotail/core/streamfield"
)

type Features = streamfield.Features

// Only allows these features and no others. The key of a registerRichTextAction is one as well.
func Only(names ...string) Features { return Features{Only: append([]string{}, names...)} }

func Without(names ...string) Features { return Features{Without: names} }

// Limit takes out of a stored text what is not allowed, and keeps the words.
func Limit(stored string, allowed Features) string {
	backend, ok := defaultBackend.Load().(backendHolder).Backend.(interface {
		Limit(stored string, allowed Features) string
	})
	if !ok || allowed.IsAll() {
		return stored
	}
	return backend.Limit(stored, allowed)
}

var featureOf = map[atom.Atom]string{
	atom.H1: "h2", atom.H2: "h2", atom.H3: "h3", atom.H4: "h4", atom.H5: "h4", atom.H6: "h4",
	atom.B: "bold", atom.Strong: "bold", atom.I: "italic", atom.Em: "italic", atom.U: "underline",
	atom.S: "strikethrough", atom.Strike: "strikethrough", atom.Del: "strikethrough", atom.Code: "code",
	atom.Sup: "superscript", atom.Sub: "subscript", atom.A: "link", atom.Ul: "ul", atom.Ol: "ol",
	atom.Blockquote: "blockquote", atom.Pre: "code-block", atom.Img: "image", atom.Table: "table", atom.Hr: "hr",
}

func (TiptapBackend) Limit(stored string, allowed Features) string {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(stored), body)
	if err != nil {
		return stored
	}
	for _, n := range nodes {
		body.AppendChild(n)
	}
	if !limit(body, allowed) {
		return stored
	}
	var out strings.Builder
	for n := range body.ChildNodes() {
		_ = html.Render(&out, n)
	}
	return out.String()
}

func limit(parent *html.Node, allowed Features) (changed bool) {
	for n, next := parent.FirstChild, (*html.Node)(nil); n != nil; n = next {
		next = n.NextSibling
		changed = limit(n, allowed) || changed
		feature := featureOf[n.DataAtom]
		if feature == "" || allowed.Allows(feature) || n.DataAtom == atom.Code && parent.DataAtom == atom.Pre {
			continue
		}
		changed = true
		switch n.DataAtom {
		case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Pre:
			rename(n, nearest(feature, allowed))
		case atom.Ul, atom.Ol:
			if other := map[string]string{"ul": "ol", "ol": "ul"}[feature]; allowed.Allows(other) {
				rename(n, other)
				continue
			}
			for item := range n.ChildNodes() {
				unwrap(item, n)
			}
			remove(n)
		case atom.Table:
			for cell := range n.Descendants() {
				if cell.DataAtom == atom.Td || cell.DataAtom == atom.Th {
					unwrap(cell, n)
				}
			}
			remove(n)
		case atom.Blockquote:
			unwrap(n, n)
			remove(n)
		case atom.Img, atom.Hr:
			remove(n)
			if parent.DataAtom == atom.P && parent.FirstChild == nil {
				remove(parent)
			}
		default: // it formats words
			for n.FirstChild != nil {
				move(n.FirstChild, n)
			}
			remove(n)
		}
	}
	return changed
}

// nearest is the heading that is left for a heading: the next larger one, or else the largest.
func nearest(feature string, allowed Features) string {
	found := "p"
	for _, heading := range []string{"h2", "h3", "h4"} {
		if strings.HasPrefix(feature, "h") && allowed.Allows(heading) && (found == "p" || heading < feature) {
			found = heading
		}
	}
	return found
}

func rename(n *html.Node, tag string) {
	n.Data, n.DataAtom, n.Attr = tag, atom.Lookup([]byte(tag)), nil
}

func remove(n *html.Node) { n.Parent.RemoveChild(n) }

func move(n, before *html.Node) {
	remove(n)
	before.Parent.InsertBefore(n, before)
}

var isBlock = map[atom.Atom]bool{
	atom.P: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Ul: true, atom.Ol: true, atom.Blockquote: true, atom.Pre: true, atom.Table: true, atom.Hr: true, atom.Div: true, atom.Figure: true,
}

// unwrap moves what is in box in front of before, with the words between two blocks in a paragraph.
func unwrap(box, before *html.Node) {
	var words *html.Node
	for n, next := box.FirstChild, (*html.Node)(nil); n != nil; n = next {
		next = n.NextSibling
		switch {
		case isBlock[n.DataAtom]:
			words = nil
			move(n, before)
		case words == nil && n.Type == html.TextNode && strings.TrimSpace(n.Data) == "":
		default:
			if words == nil {
				words = &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
				before.Parent.InsertBefore(words, before)
			}
			remove(n)
			words.AppendChild(n)
		}
	}
}
