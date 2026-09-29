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
	"sync/atomic"
)

// storageHolder wraps the installed backend so the atomic value always holds the
// same type, whatever backend it is.
type storageHolder struct {
	storage StorageBackend
}

// URL is the public URL of an image. It is its storage path turned into a URL by
// the backend the app stores files with, so it is stable for as long as the file
// is. The zero value and a record with no file give an empty string, so a template
// can render it without checking.
func (i Image) URL() string { return storedURL(i.File) }

// URL is the public URL of a document.
func (d Document) URL() string { return storedURL(d.File) }

// storedURL maps a storage path to its public URL. A record carries no backend of
// its own, so this asks the one the app installed; without an app — a unit test, a
// template rendering a record built by hand — it is the local convention.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	if b := storageForURLs(); b != nil {
		return b.URL(storedPath)
	}
	return localURL(storedPath)
}

// localURL is the convention of the disk backend: a file under the media
// directory is served at /media/<path>. It is the one place the rule lives; the
// backend asks for it too.
func localURL(storedPath string) string {
	return "/media/" + strings.TrimPrefix(strings.TrimSpace(storedPath), "/")
}

// UseDefaultStorage makes b the backend public URLs are built from. Setting it to
// nil puts the local convention back.
func UseDefaultStorage(b StorageBackend) {
	defaultStorage.Store(storageHolder{storage: b})
}

// storageForURLs returns the installed backend, or nil when there is none.
func storageForURLs() StorageBackend {
	holder, ok := defaultStorage.Load().(storageHolder)
	if !ok {
		return nil
	}
	return holder.storage
}

// defaultStorage is what storedURL asks. It is set by the app at startup, the way
// page.SetDefaultBaseURL and page.UseDefaultDB are, because a stored record has to
// be able to produce its URL without being handed a store.
var defaultStorage atomic.Value // storageHolder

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
