package streamfield

import (
	"context"
	"strings"
)

// Constraints on a chooser block: which pages, documents or images it may
// reference.
//
// A chooser's stored payload is one id, so the constraint cannot travel with the
// content. It lives on the block type instead — captured when the block is
// registered — and is read back from the registry whenever a stored block is
// resolved. That is why one type ID covers one set of allowed types: two
// schemas wanting different sets need different names (see
// blocks.RegisterPageChooser).
//
// Two places ask about a constraint, and they ask the same question:
//
//   - the admin's picker, which must not offer what the block would refuse;
//   - the renderer, which must not emit a reference the block no longer allows.
type Constraints struct {
	// PageTypes are allowed page content types ("shop.ProductPage"). Empty means
	// any page.
	PageTypes []string
	// DocumentTypes are allowed document extensions without the dot ("pdf").
	// Empty means any document.
	DocumentTypes []string
	// ImageTypes are allowed image formats as lowercase extensions without the
	// dot ("jpeg", "png"). Empty means any image.
	ImageTypes []string
	// LiveOnly restricts a page chooser to published pages. A chooser is filled
	// in by an editor who means to show the page, and a draft shows nothing.
	LiveOnly bool
}

// ConstrainedBlock is implemented by a chooser block that restricts what it may
// reference. The admin reads it to filter its picker; a block reads its own to
// check a stored reference before rendering it.
type ConstrainedBlock interface {
	// Constraints returns the block's own restriction.
	Constraints() Constraints
}

// BlockConstraints returns the constraints of a block, and whether it has any.
// An unconstrained block (the plain page_chooser and friends) answers false, so
// callers can skip a lookup they do not need.
func BlockConstraints(b Block) (Constraints, bool) {
	c, ok := b.(ConstrainedBlock)
	if !ok {
		return Constraints{}, false
	}
	return c.Constraints(), true
}

// PageInfoResolver reports the content type and publish state of a page. It is
// what a constrained page chooser checks a stored id against, and it is
// separate from PageResolver — which only produces a URL — so an application
// that never uses the check keeps its existing resolver.
type PageInfoResolver func(ctx context.Context, pageID uint) (contentType string, live bool, err error)

// DocumentTypeResolver reports a document's MIME type. A constrained document
// chooser compares it against its allowed extensions.
type DocumentTypeResolver func(ctx context.Context, documentID uint) (mimeType string, err error)

// ImageTypeResolver reports an image's MIME type, the same way, for images.
type ImageTypeResolver func(ctx context.Context, imageID uint) (mimeType string, err error)

// WithPageInfoResolver stores a page-info resolver in the context (a request-
// scoped override; the process-wide default is installed by the serving layer).
func WithPageInfoResolver(ctx context.Context, r PageInfoResolver) context.Context {
	return context.WithValue(ctx, pageInfoResolverKey, r)
}

// WithDocumentTypeResolver stores a document-type resolver in the context.
func WithDocumentTypeResolver(ctx context.Context, r DocumentTypeResolver) context.Context {
	return context.WithValue(ctx, documentTypeResolverKey, r)
}

// WithImageTypeResolver stores an image-type resolver in the context.
func WithImageTypeResolver(ctx context.Context, r ImageTypeResolver) context.Context {
	return context.WithValue(ctx, imageTypeResolverKey, r)
}

// PageInfoResolverFrom returns the page-info resolver for ctx, falling back to
// the process-wide defaults. Nil means the application installed none, which is
// what makes a constrained chooser log rather than guess.
func PageInfoResolverFrom(ctx context.Context) PageInfoResolver {
	if r, ok := ctx.Value(pageInfoResolverKey).(PageInfoResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.PageInfo
	}
	return nil
}

// DocumentTypeResolverFrom returns the document-type resolver for ctx.
func DocumentTypeResolverFrom(ctx context.Context) DocumentTypeResolver {
	if r, ok := ctx.Value(documentTypeResolverKey).(DocumentTypeResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.DocumentType
	}
	return nil
}

// ImageTypeResolverFrom returns the image-type resolver for ctx.
func ImageTypeResolverFrom(ctx context.Context) ImageTypeResolver {
	if r, ok := ctx.Value(imageTypeResolverKey).(ImageTypeResolver); ok && r != nil {
		return r
	}
	if d := defaultResolversNow(); d != nil {
		return d.ImageType
	}
	return nil
}

// AllowsPageType reports whether a page content type is one this constraint
// allows. An empty list allows every type.
func (c Constraints) AllowsPageType(contentType string) bool {
	return allowsOne(c.PageTypes, contentType)
}

// AllowsDocumentExt reports whether a document extension (with or without its
// dot, in any case) is allowed. An empty list allows every document.
func (c Constraints) AllowsDocumentExt(ext string) bool {
	return allowsOne(c.DocumentTypes, ext)
}

// AllowsImageExt reports whether an image format is allowed. An empty list
// allows every image.
func (c Constraints) AllowsImageExt(ext string) bool {
	return allowsOne(c.ImageTypes, ext)
}

// allowsOne compares against a list, in one spelling. No list is no
// restriction: every constraint here reads "nothing declared" as "anything",
// which is what an unconstrained chooser is.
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

// CanonicalExt spells an extension, or a content type, the one way a constraint
// is written and read back: lower case, without a leading dot, and with the
// second common spelling of a format folded onto the first, so "JPG", ".jpg"
// and "jpeg" are one format. One spelling everywhere is what lets a registered
// list, the admin's picker and a render check agree without comparing twice.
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

// extAliases folds the alternatives a file extension is written with onto the
// spelling the MIME table produces (see ExtOfMime), so a constraint written
// "jpg" still matches a file whose MIME type says "jpeg".
var extAliases = map[string]string{"jpg": "jpeg", "tif": "tiff"}

// ExtOfMime maps a MIME type to the extension constraints are written in, so
// "application/pdf" matches "pdf" and "image/jpeg" matches "jpeg". It is the
// one conversion every caller compares through — the render check on a stored
// reference and the admin's picker filter — because two callers that disagree
// would offer what they refuse to render.
//
// A MIME type the table does not know falls back to its subtype
// ("image/heic" -> "heic"), and a bare word is compared as itself, so a
// constraint spelled as a full MIME type still matches.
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

// MimesForExt returns the MIME types that map to an extension, so a filter
// written in the extension vocabulary ("jpeg") can be answered by a database
// that stores MIME types ("image/jpeg"). An extension no MIME type maps to
// returns nothing, which is a filter that matches nothing.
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

// mimeExtensions is the MIME-to-extension table every constraint comparison
// goes through. It mirrors what the media library can store — core/media serves
// a file by its extension — so an editor writes what they see.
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
