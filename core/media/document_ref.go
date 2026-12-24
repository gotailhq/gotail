package media

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/internal/together"
)

// DocumentRef is a document field: it stores the ID.
type DocumentRef uint

// HTML renders the document as a download link, or nothing when it cannot be resolved.
func (r DocumentRef) HTML() template.HTML {
	if r == 0 {
		return ""
	}
	ctx := context.Background()
	resolver := streamfield.ResolversFrom(ctx).Document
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

// Get is the record, an empty one without a document: {{.Program.Get.URL}}.
func (r DocumentRef) Get() (DocumentModel, error) {
	m, s := NewDocument(), defaultStore.Load()
	if s == nil || r == 0 {
		return m, nil
	}
	err := together.First(s.db, m, uint(r))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return m, err
}
