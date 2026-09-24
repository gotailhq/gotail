package streamfield_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/streamfield"
)

// TestExtOfMime covers the conversion every constraint comparison goes through:
// a stored MIME type to the extension a constraint is written in.
func TestExtOfMime(t *testing.T) {
	for mime, want := range map[string]string{
		"application/pdf":           "pdf",
		"text/plain; charset=utf-8": "txt",
		"IMAGE/JPEG":                "jpeg",
		"image/svg+xml":             "svg",
		// A MIME type the table does not know falls back to its subtype, so a
		// format nobody listed still compares against something.
		"image/heic": "heic",
		"":           "",
	} {
		if got := streamfield.ExtOfMime(mime); got != want {
			t.Errorf("ExtOfMime(%q) = %q, want %q", mime, got, want)
		}
	}
}

// TestCanonicalExt pins the spelling: case and a leading dot are dropped, and
// the two ways of writing one format meet.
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

// TestConstraintsAllow covers the questions a block asks about its own rules:
// an empty list is "anything", and the compared value is written however the
// caller happened to write it.
func TestConstraintsAllow(t *testing.T) {
	c := streamfield.Constraints{
		PageTypes:     []string{"shop.ProductPage"},
		DocumentTypes: []string{"pdf"},
		ImageTypes:    []string{"jpeg", "png"},
	}
	if !c.AllowsPageType("shop.ProductPage") {
		t.Error("the declared page type was refused")
	}
	if c.AllowsPageType("news.NewsPage") {
		t.Error("a page type outside the list was allowed")
	}
	if !c.AllowsDocumentExt("PDF") || !c.AllowsDocumentExt(".pdf") {
		t.Error("the declared document extension was refused")
	}
	if c.AllowsDocumentExt("docx") {
		t.Error("a document extension outside the list was allowed")
	}
	if !c.AllowsImageExt("JPG") || !c.AllowsImageExt("png") {
		t.Error("a declared image format was refused")
	}
	if c.AllowsImageExt("svg") {
		t.Error("an image format outside the list was allowed")
	}

	// No list means no restriction, in every dimension.
	var any streamfield.Constraints
	if !any.AllowsPageType("anything.AtAll") || !any.AllowsDocumentExt("exe") || !any.AllowsImageExt("svg") {
		t.Error("an empty constraint should allow everything")
	}
}
