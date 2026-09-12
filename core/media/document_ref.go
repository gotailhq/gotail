package media

import (
	"context"
	"fmt"
	"html"
	"html/template"

	"github.com/gotailhq/gotails/core/streamfield"
)

// DocumentRef is a first-class document field: it stores only the document ID
// in a plain integer column and resolves to a download link at render time.
// Until dedicated documents exist, document records are media records; the
// resolver (and therefore this field) will gain a title once the Document
// model lands.
type DocumentRef uint

// HTML renders the referenced document as a download link for public
// templates; the zero value or a failed resolution renders nothing.
func (r DocumentRef) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	resolver := streamfield.DocumentResolverFrom(ctx)
	if resolver == nil {
		return ""
	}
	href, err := resolver(ctx, uint(r))
	if err != nil {
		return ""
	}
	return template.HTML(fmt.Sprintf(`<a class="document-link" href="%s">Download document</a>`, html.EscapeString(href)))
}
