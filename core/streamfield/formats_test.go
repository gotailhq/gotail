package streamfield_test

import (
	"testing"

	"gotail.org/core/streamfield"
)

func TestExtOfMime(t *testing.T) {
	for mime, want := range map[string]string{
		"application/pdf":           "pdf",
		"text/plain; charset=utf-8": "txt",
		"IMAGE/JPEG":                "jpeg",
		"image/svg+xml":             "svg",
		// An unknown MIME type falls back to its subtype.
		"image/heic": "heic",
		"":           "",
	} {
		if got := streamfield.ExtOfMime(mime); got != want {
			t.Errorf("ExtOfMime(%q) = %q, want %q", mime, got, want)
		}
	}
}

func TestCanonicalExt(t *testing.T) {
	for in, want := range map[string]string{
		"PDF":          "pdf",
		".png":         "png",
		"JPG":          "jpeg",
		".jpeg":        "jpeg",
		"tif":          "tiff",
		"shop.Product": "shop.product",
	} {
		if got := streamfield.CanonicalExt(in); got != want {
			t.Errorf("CanonicalExt(%q) = %q, want %q", in, got, want)
		}
	}
}
