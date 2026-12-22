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

// slug reduces a name to lower-case ASCII letters and digits, with dashes between them.
func slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if s := b.String(); s != "" && !strings.HasSuffix(s, "-") {
			b.WriteByte('-')
		}
	}
	out := b.String()
	return strings.Trim(out[:min(len(out), 60)], "-")
}

// firstSlug is the slug of the first name that has one, or "file".
func firstSlug(names ...string) string {
	for _, name := range names {
		if s := slug(name); s != "" {
			return s
		}
	}
	return "file"
}

// baseName is the last element of a client's path, which may use backslashes. It is empty
// for an empty path.
func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

func withoutExt(filename string) string {
	return strings.TrimSuffix(filename, filepath.Ext(filename))
}

// safeExt reports whether an extension is short and holds only ASCII letters and digits.
func safeExt(ext string) bool {
	return len(ext) >= 2 && len(ext) <= 10 && slug(ext[1:]) == strings.ToLower(ext[1:])
}
