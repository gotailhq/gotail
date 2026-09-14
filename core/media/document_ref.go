package media

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"strings"

	"github.com/gotailhq/gotail/core/streamfield"
)

// DocumentRef is a first-class document field: it stores only the document ID
// in a plain integer column and resolves to a download link at render time.
type DocumentRef uint

// HTML renders the referenced document as a download link for public
// templates; the zero value or a failed resolution renders nothing. The link
// text is the document's title, falling back to "Download document".
func (r DocumentRef) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	resolver := streamfield.DocumentResolverFrom(ctx)
	if resolver == nil {
		return ""
	}
	href, title, err := resolver(ctx, uint(r))
	if err != nil {
		return ""
	}
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Download document"
	}
	return template.HTML(fmt.Sprintf(`<a class="document-link" href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(label)))
}
