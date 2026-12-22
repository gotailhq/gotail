package media

import (
	"context"
	"testing"

	"github.com/gotailhq/gotail/core/streamfield"
)

func TestImageRefHTML(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Media: func(_ context.Context, id uint) (string, string, error) {
			return "/media/img.webp", "alt text", nil
		},
	})
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	if got := ImageRef(7).HTML(); got != `<img src="/media/img.webp" alt="alt text">` {
		t.Errorf("ImageRef.HTML = %v", got)
	}
	if got := ImageRef(0).HTML(); got != "" {
		t.Errorf("zero ImageRef should render empty, got %v", got)
	}
}

func TestDocumentRefHTML(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Document: func(_ context.Context, id uint) (string, string, error) {
			return "/media/doc.pdf", "Annual Report 2025", nil
		},
	})
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	if got := DocumentRef(3).HTML(); got != `<a class="document-link" href="/media/doc.pdf">Annual Report 2025</a>` {
		t.Errorf("DocumentRef.HTML = %v", got)
	}
	if got := DocumentRef(0).HTML(); got != "" {
		t.Errorf("zero DocumentRef should render empty, got %v", got)
	}
}

func TestDocumentRefHTMLEmptyTitle(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Document: func(_ context.Context, id uint) (string, string, error) {
			return "/media/doc.pdf", "", nil
		},
	})
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	if got := DocumentRef(3).HTML(); got != `<a class="document-link" href="/media/doc.pdf">Download document</a>` {
		t.Errorf("DocumentRef.HTML = %v", got)
	}
}
