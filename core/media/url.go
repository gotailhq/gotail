package media

import (
	"path/filepath"
	"strings"
	"sync/atomic"
)

// storageHolder gives atomic.Value one concrete type, whatever the backend is.
type storageHolder struct {
	storage StorageBackend
}

// URL is the public URL of an image, or an empty string when it has no file.
func (i Image) URL() string { return storedURL(i.File) }

// URL is the public URL of a document.
func (d Document) URL() string { return storedURL(d.File) }

// storedURL asks the backend the app installed, or uses localURL when there is none.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	if b := storageForURLs(); b != nil {
		return b.URL(storedPath)
	}
	return localURL(storedPath)
}

// localURL is the disk backend's convention: a file is served at /media/<path>.
func localURL(storedPath string) string {
	return "/media/" + strings.TrimPrefix(strings.TrimSpace(storedPath), "/")
}

// UseDefaultStorage makes b the backend that builds public URLs; nil restores localURL.
func UseDefaultStorage(b StorageBackend) {
	defaultStorage.Store(storageHolder{storage: b})
}

func storageForURLs() StorageBackend {
	holder, ok := defaultStorage.Load().(storageHolder)
	if !ok {
		return nil
	}
	return holder.storage
}

// defaultStorage is process-wide because a record builds its URL without a store.
var defaultStorage atomic.Value // storageHolder

// slugStem drops a name's extension and reduces the rest to lower-case ASCII letters,
// digits, dots and dashes. It returns "" when nothing is left.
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
			// Never at either end, where it could read as a path element.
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
	// "." and ".." are path elements, not names.
	out := strings.Trim(b.String(), "-.")
	if out == "." || out == ".." {
		return ""
	}
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-.")
	}
	if strings.Trim(out, ".-") == "" {
		return ""
	}
	return out
}

// safeExt reports whether an extension is short and holds only ASCII letters and digits.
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
