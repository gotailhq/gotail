package media

import (
	"context"
	"fmt"
	"html"
	"html/template"

	"github.com/gotailhq/gotail/core/streamfield"
)

// ImageRef is an image field: it stores the image's ID and renders as an <img>.
type ImageRef uint

// HTML renders the image as an <img>, or nothing when it cannot be resolved.
func (r ImageRef) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	resolver := streamfield.ResolversFrom(ctx).Media
	if resolver == nil {
		return ""
	}
	src, alt, err := resolver(ctx, uint(r))
	if err != nil {
		return ""
	}
	return template.HTML(fmt.Sprintf(`<img src="%s" alt="%s">`, html.EscapeString(src), html.EscapeString(alt)))
}
