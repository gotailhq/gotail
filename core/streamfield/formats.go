package streamfield

import "strings"

// extAliases maps an extension to the name of its format.
var extAliases = map[string]string{"jpg": "jpeg", "tif": "tiff", "svg+xml": "svg"}

// CanonicalExt returns the format of an extension, in lower case and without a leading
// dot, so "JPG", ".jpg" and "jpeg" are one format.
func CanonicalExt(s string) string {
	ext := strings.ToLower(strings.TrimPrefix(s, "."))
	if format, ok := extAliases[ext]; ok {
		return format
	}
	return ext
}

// ExtsOf returns the extensions of a format: "jpeg" and "jpg" for either of them.
func ExtsOf(format string) []string {
	format = CanonicalExt(format)
	exts := []string{format}
	for ext, of := range extAliases {
		if of == format {
			exts = append(exts, ext)
		}
	}
	return exts
}
