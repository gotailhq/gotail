package formfield_test

import (
	"slices"
	"testing"

	"gotail.org/internal/formfield"
)

func TestCanonicalExt(t *testing.T) {
	for in, want := range map[string]string{
		"PDF":   "pdf",
		".png":  "png",
		"JPG":   "jpeg",
		".jpeg": "jpeg",
		"tif":   "tiff",
		".Epub": "epub",
	} {
		got := formfield.CanonicalExt(in)
		if got != want {
			t.Errorf("CanonicalExt(%q) = %q, want %q", in, got, want)
		}
		if exts := formfield.ExtsOf(in); !slices.Contains(exts, got) || len(exts) > 2 {
			t.Errorf("ExtsOf(%q) = %q", in, exts)
		}
	}
}
