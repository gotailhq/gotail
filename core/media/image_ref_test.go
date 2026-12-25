package media

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gotail.org/core/streamfield"
)

func TestImageRef(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Media: func(_ context.Context, id uint, filter string) (streamfield.Picture, error) {
			if id != 7 {
				return streamfield.Picture{URL: "/media/broken.webp"}, errors.New("gone")
			}
			p := streamfield.Picture{URL: "/media/img.webp?" + filter, Alt: `"so"`, Width: 8, Height: 6}
			if filter == "fill-4x4" {
				p.Focus = "63% 40%"
			}
			return p, nil
		},
	})
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	html := func(r ImageRef, filter ...string) string {
		t.Helper()
		out, err := r.HTML(filter...)
		if err != nil {
			t.Error(err)
		}
		return string(out)
	}
	if got := html(7); got != `<img src="/media/img.webp?" alt="&#34;so&#34;" width="8" height="6">` {
		t.Errorf("HTML = %s", got)
	}
	if got := html(7, "fill-8x6", "format-webp"); !strings.Contains(got, `?fill-8x6|format-webp"`) {
		t.Errorf("HTML with filters = %s", got)
	}
	if got, err := ImageRef(7).URL("width-8"); got != "/media/img.webp?width-8" || err != nil {
		t.Errorf("URL = %s, %v", got, err)
	}
	for filter, want := range map[string]string{"fill-4x4": "63% 40%", "width-8": "50% 50%"} {
		if got, err := ImageRef(7).FocalPoint(filter); got != want || err != nil {
			t.Errorf("FocalPoint in %s = %s, %v", filter, got, err)
		}
	}
	if got, err := ImageRef(0).FocalPoint(); got != "50% 50%" || err != nil {
		t.Errorf("FocalPoint without an image = %s, %v", got, err)
	}
	if got := html(0) + html(3, "width-8"); got != "" {
		t.Errorf("without an image there is %s", got)
	}
	for _, r := range []ImageRef{0, 7} {
		if _, err := r.HTML("wide-8"); err == nil {
			t.Error("a filter that does not exist is not reported")
		}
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
