package streamfield

import (
	"strings"
)

// Constraints restrict which pages, documents or images a chooser block may
// reference. An empty list allows everything.
//
// They belong to the registered block type and not to the stored content, so schemas
// that need different sets must register different type IDs.
type Constraints struct {
	// PageTypes are page content types, such as "shop.ProductPage".
	PageTypes []string
	// DocumentTypes are file extensions without the dot, such as "pdf".
	DocumentTypes []string
	// ImageTypes are image formats without the dot, such as "jpeg".
	ImageTypes []string
	// LiveOnly restricts a page chooser to published pages.
	LiveOnly bool
}

// ConstrainedBlock is implemented by a chooser block that restricts what it may
// reference.
type ConstrainedBlock interface {
	Constraints() Constraints
}

// BlockConstraints returns the constraints of a block, and whether it is a
// ConstrainedBlock.
func BlockConstraints(b Block) (Constraints, bool) {
	c, ok := b.(ConstrainedBlock)
	if !ok {
		return Constraints{}, false
	}
	return c.Constraints(), true
}

// AllowsPageType reports whether a page content type is allowed.
func (c Constraints) AllowsPageType(contentType string) bool {
	return allowsOne(c.PageTypes, contentType)
}

// AllowsDocumentExt reports whether a document extension is allowed.
func (c Constraints) AllowsDocumentExt(ext string) bool {
	return allowsOne(c.DocumentTypes, ext)
}

// AllowsImageExt reports whether an image format is allowed.
func (c Constraints) AllowsImageExt(ext string) bool {
	return allowsOne(c.ImageTypes, ext)
}

func allowsOne(list []string, want string) bool {
	if len(list) == 0 {
		return true
	}
	want = CanonicalExt(want)
	for _, allowed := range list {
		if CanonicalExt(allowed) == want {
			return true
		}
	}
	return false
}

// CanonicalExt returns an extension or a content type in lower case, without a
// leading dot and with aliases resolved, so "JPG", ".jpg" and "jpeg" are one format.
func CanonicalExt(s string) string {
	out := make([]rune, 0, len(s))
	for i, r := range s {
		if i == 0 && r == '.' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r = r + ('a' - 'A')
		}
		out = append(out, r)
	}
	ext := string(out)
	if alias, ok := extAliases[ext]; ok {
		return alias
	}
	return ext
}

// extAliases maps an extension to the spelling used in mimeExtensions.
var extAliases = map[string]string{"jpg": "jpeg", "tif": "tiff"}

// ExtOfMime maps a MIME type to the extension constraints are written in. An unknown
// type falls back to its subtype ("image/heic" to "heic").
func ExtOfMime(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i]) // "text/plain; charset=utf-8"
	}
	if ext, ok := mimeExtensions[m]; ok {
		return ext
	}
	if i := strings.IndexByte(m, '/'); i >= 0 {
		return m[i+1:]
	}
	return m
}

// MimesForExt returns the MIME types that map to an extension.
func MimesForExt(ext string) []string {
	ext = CanonicalExt(ext)
	if ext == "" {
		return nil
	}
	var out []string
	for mime, mapped := range mimeExtensions {
		if CanonicalExt(mapped) == ext {
			out = append(out, mime)
		}
	}
	return out
}

var mimeExtensions = map[string]string{
	"application/pdf":               "pdf",
	"application/zip":               "zip",
	"application/rtf":               "rtf",
	"text/plain":                    "txt",
	"text/markdown":                 "md",
	"text/csv":                      "csv",
	"image/jpeg":                    "jpeg",
	"image/jpg":                     "jpeg",
	"image/png":                     "png",
	"image/gif":                     "gif",
	"image/webp":                    "webp",
	"image/svg+xml":                 "svg",
	"image/tiff":                    "tiff",
	"image/bmp":                     "bmp",
	"image/avif":                    "avif",
	"application/msword":            "doc",
	"application/vnd.ms-excel":      "xls",
	"application/vnd.ms-powerpoint": "ppt",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
}
