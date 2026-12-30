package streamfield

import "gotail.org/internal/formfield"

// CanonicalExt returns the format of an extension, in lower case and without a leading
// dot, so "JPG", ".jpg" and "jpeg" are one format.
func CanonicalExt(s string) string { return formfield.CanonicalExt(s) }

// ExtsOf returns the extensions of a format: "jpeg" and "jpg" for either of them.
func ExtsOf(format string) []string { return formfield.ExtsOf(format) }
