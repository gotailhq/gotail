// Media file names and URLs.
//
// A stored path is the public URL: /media/ plus the path a backend stored, so
//
//	images/original/team-photo-f064848d.png
//
// is served at /media/images/original/team-photo-f064848d.png. There is no second
// name to keep in step with the first, which is the point — a URL that is derived
// from a path by a rule is a rule that can disagree with the path.
//
// The name carries three things: the kind (a directory), the original filename as
// a slug, and a short content hash. The hash is what makes the name unique and is
// why a name can never be taken by different contents; the slug is what makes it
// readable. Nothing derives one from the other, and nothing parses the name back
// apart: the request names a path, and either that path is stored or it is not.

package media

import (
	"path/filepath"
	"strings"
)

// URL is the public URL of an image. It is its storage path with the media
// prefix, so it is stable for as long as the file is. The zero value and a record
// with no file give an empty string, so a template can render it without checking.
func (i Image) URL() string { return storedURL(i.File) }

// URL is the public URL of a document.
func (d Document) URL() string { return storedURL(d.File) }

// storedURL maps a storage path to its public URL.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	return "/media/" + strings.TrimPrefix(storedPath, "/")
}

// slugStem reduces a filename to something safe to put in a path: lower case, with
// runs of anything that is not a letter, a digit or a dot replaced by a single
// dash. The extension is dropped, since the stored file gets its own.
//
// It runs once, at upload, and the result is stored. Two different source names
// that reduce to the same stem are not a problem: the hash after the stem is what
// makes the name unique, and a stem is only there to be read.
func slugStem(name string, ext string) string {
	base := filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.TrimSuffix(base, strings.TrimSpace(ext))

	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r == '.':
			// Kept only inside a name; never at either end, where it would read
			// as a path element of its own.
			if b.Len() > 0 {
				b.WriteRune(r)
				dash = false
			}
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	// "." and ".." are the two stems that must never be produced: they are path
	// elements, not names, and an empty stem is dropped by the caller instead.
	out := strings.Trim(b.String(), "-.")
	if out == "." || out == ".." {
		return ""
	}
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-.")
	}
	// A slug that is only dots and dashes is not a name; treat it as none.
	if strings.Trim(out, ".-") == "" {
		return ""
	}
	return out
}

// safeExt reports whether an extension is one this package can have produced.
// Only letters, digits and one leading dot: an extension becomes part of a file
// path, so anything with a separator, a dot-dot or a NUL is refused.
func safeExt(ext string) bool {
	if len(ext) < 2 || len(ext) > 10 {
		return false
	}
	for _, r := range ext[1:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
