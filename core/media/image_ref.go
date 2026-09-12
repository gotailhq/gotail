package media

import (
	"context"
	"fmt"
	"html"
	"html/template"

	"github.com/gotailhq/gotails/core/streamfield"
)

// ImageRef is a first-class image field: it stores only the media record ID
// in a plain integer column and resolves to <img> markup at render time.
// The alt text comes from the media record, like the image_chooser block.
type ImageRef uint

// HTML renders the referenced image for public templates; the zero value or
// a failed resolution renders nothing instead of failing the page.
func (r ImageRef) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	resolver := streamfield.MediaResolverFrom(ctx)
	if resolver == nil {
		return ""
	}
	src, alt, err := resolver(ctx, uint(r))
	if err != nil {
		return ""
	}
	return template.HTML(fmt.Sprintf(`<img src="%s" alt="%s">`, html.EscapeString(src), html.EscapeString(alt)))
}
