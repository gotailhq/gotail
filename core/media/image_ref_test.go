package media

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gotail.org/core/streamfield"
)

func TestImageRef(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Media: func(_ context.Context, id uint, filter string) (Rendition, error) {
			if id != 7 {
				return Rendition{URL: "/media/broken.webp"}, errors.New("gone")
			}
			p := Rendition{URL: "/media/img.webp?" + filter, Alt: `"so"`, Width: 8, Height: 6}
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
	cropped, err := ImageRef(7).Rendition("fill-4x4")
	if got, _ := json.Marshal(cropped); err != nil || string(got) != `{"url":"/media/img.webp?fill-4x4","alt":"\"so\"","width":8,"height":6,"focus":"63% 40%"}` {
		t.Errorf("Rendition = %s, %v", got, err)
	}
	if none, err := ImageRef(0).Rendition("fill-4x4"); none != (Rendition{}) || err != nil {
		t.Errorf("Rendition without an image = %+v, %v", none, err)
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
