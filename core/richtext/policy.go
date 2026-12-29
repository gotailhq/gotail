package richtext

import (
	"context"
	"html/template"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"

	"gotail.org/core/streamfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/together"
)

// Policy says which HTML a rich text may hold.
var Policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "strong", "em", "u", "s", "a", "ul", "ol", "li",
		"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
		"b", "i", "div", "hr", "sub", "sup",
		"img", "figure", "figcaption", "table", "thead", "tbody", "tr", "th", "td")
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("src", "alt", "width", "height").OnElements("img")
	p.AllowAttrs("colspan", "rowspan").Matching(bluemonday.Integer).OnElements("th", "td")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^[aAiI1]$`)).OnElements("ol") // a text may refer to "b)"
	AllowURLs(p)
	return p
}()

// AllowURLs lets p keep web, mail, phone and relative links, and references for Resolve. It
// refuses javascript: and data:.
func AllowURLs(p *bluemonday.Policy) {
	p.AllowURLSchemes("http", "https", "mailto", "tel", "page", "document", "image")
	p.AllowRelativeURLs(true)
}

// Sanitize returns the HTML with everything outside Policy stripped.
func Sanitize(html string) string { return Policy.Sanitize(html) }

var reference = regexp.MustCompile(`^(page|document|image):([0-9]{1,18})([?#].*)?$`)

// Reference reads an address like "page:7", "document:3" or "image:5". rest is what follows
// the id, as in "page:7#prices".
func Reference(address string) (kind string, id uint, rest string, ok bool) {
	parts := reference.FindStringSubmatch(address)
	if parts == nil {
		return "", 0, "", false
	}
	n, _ := strconv.ParseUint(parts[2], 10, lookup.IDBits) // too large is the largest id, which nothing has
	return parts[1], uint(n), parts[3], true
}

func References(text string, add func(kind string, id uint)) {
	for _, kind := range []string{"page", "document", "image"} {
		pieces := strings.Split(text, kind+":")
		for i, rest := range pieces[1:] {
			before := pieces[i]
			if strings.HasSuffix(before, `"`) || strings.HasSuffix(before, "'") {
				before = before[:len(before)-1]
			}
			if !strings.HasSuffix(strings.TrimRight(before, " "), "=") {
				continue // it is a word, and no address
			}
			digits := rest[:len(rest)-len(strings.TrimLeft(rest, "0123456789"))]
			if id, err := strconv.ParseUint(digits, 10, lookup.IDBits); err == nil {
				add(kind, uint(id))
			}
		}
	}
}

// Resolve puts addresses in place of the references in safe HTML: <a href="page:7"> and
// <img src="image:5">. What is not online any more loses its link, and an image goes.
func Resolve(ctx context.Context, safe string) template.HTML {
	ctx = together.Announce(ctx, streamfield.ResolversFrom(ctx).Announce, func(add func(kind string, id uint)) { References(safe, add) })
	var out strings.Builder
	var links []bool // whether each open link was written
	tokens := html.NewTokenizer(strings.NewReader(safe))
	for tokens.Next() != html.ErrorToken {
		raw := string(tokens.Raw())
		tok := tokens.Token()
		shown := true
		switch {
		case tok.Type == html.TextToken:
		case tok.Data == "a" && tok.Type == html.EndTagToken && len(links) > 0:
			shown = links[len(links)-1]
			links = links[:len(links)-1]
		case tok.Data == "a" && tok.Type == html.StartTagToken:
			raw, shown = resolve(ctx, tok, raw)
			links = append(links, shown)
		case tok.Data == "img":
			raw, shown = resolve(ctx, tok, raw)
		}
		if shown {
			out.WriteString(raw)
		}
	}
	return template.HTML(out.String())
}

// resolve returns the tag with the address of what it refers to, or false when that is gone.
func resolve(ctx context.Context, tok html.Token, raw string) (string, bool) {
	at := slices.IndexFunc(tok.Attr, func(a html.Attribute) bool { return a.Key == "href" || a.Key == "src" })
	if at < 0 {
		return raw, true
	}
	kind, id, rest, ok := Reference(tok.Attr[at].Val)
	if !ok {
		return raw, true
	}
	url, picture := address(ctx, kind, id)
	if url == "" {
		return "", false
	}
	tok.Attr[at].Val = url + rest
	if tok.Data != "img" {
		return tok.String(), true
	}
	has := func(key string) bool {
		return slices.ContainsFunc(tok.Attr, func(a html.Attribute) bool { return a.Key == key })
	}
	if !has("alt") {
		tok.Attr = append(tok.Attr, html.Attribute{Key: "alt", Val: picture.Alt})
	}
	if picture.Width > 0 && picture.Height > 0 && !has("width") && !has("height") { // or the text jumps when it is there
		tok.Attr = append(tok.Attr, html.Attribute{Key: "width", Val: strconv.Itoa(picture.Width)}, html.Attribute{Key: "height", Val: strconv.Itoa(picture.Height)})
	}
	return tok.String(), true
}

// address returns nothing for what does not exist or is not online. picture is that of an image.
func address(ctx context.Context, kind string, id uint) (url string, picture streamfield.Rendition) {
	r, err := streamfield.ResolversFrom(ctx), error(nil)
	switch {
	case kind == "page" && r.Page != nil:
		url, _, err = r.Page(ctx, id)
	case kind == "document" && r.Document != nil:
		url, _, err = r.Document(ctx, id)
	case kind == "image" && r.Media != nil:
		picture, err = r.Media(ctx, id, "")
		url = picture.URL
	}
	if err != nil {
		return "", picture
	}
	return url, picture
}
