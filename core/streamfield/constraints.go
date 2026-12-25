package streamfield

import "strings"

// CanonicalExt returns an extension or a content type in lower case, without a
// leading dot and with aliases resolved, so "JPG", ".jpg" and "jpeg" are one format.
func CanonicalExt(s string) string {
	ext := strings.ToLower(strings.TrimPrefix(s, "."))
	if alias, ok := extAliases[ext]; ok {
		return alias
	}
	return ext
}

// extAliases maps an extension to the spelling used in mimeExtensions.
var extAliases = map[string]string{"jpg": "jpeg", "tif": "tiff"}

// ExtOfMime is the extension that stands for a MIME type in a chooser. An unknown type falls
// back to its subtype ("image/heic" to "heic").
func ExtOfMime(mime string) string {
	m, _, _ := strings.Cut(strings.ToLower(mime), ";") // "text/plain; charset=utf-8"
	m = strings.TrimSpace(m)
	if ext, ok := mimeExtensions[m]; ok {
		return ext
	}
	return m[strings.IndexByte(m, '/')+1:]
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
