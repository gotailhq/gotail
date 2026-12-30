package media

import (
	"path/filepath"
	"strings"
	"sync/atomic"

	"gotail.org/internal/slugs"
)

// URL is the public URL of an image, or an empty string when it has no file.
func (i Image) URL() string { return storedURL(i.File) }

func (d Document) URL() string { return storedURL(d.File) }

// storedURL asks the backend the app installed, or uses localURL when there is none.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	if s := defaultStore.Load(); s != nil {
		return s.FileURL(storedPath)
	}
	return localURL(storedPath)
}

// localURL is the disk backend's convention: a file is served at /media/<path>.
func localURL(storedPath string) string {
	return "/media/" + strings.TrimPrefix(strings.TrimSpace(storedPath), "/")
}

// UseDefaultStore sets the process-wide store: a field knows only the ID of its image.
func UseDefaultStore(s *Store) { defaultStore.Store(s) }

var defaultStore atomic.Pointer[Store]

// firstSlug is the slug of the first name that has one, at most 60 characters long, or "file".
func firstSlug(names ...string) string {
	for _, name := range names {
		if s := slugs.Of(name); s != "" {
			return strings.TrimRight(s[:min(len(s), 60)], "-")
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
	return len(ext) >= 2 && len(ext) <= 10 && slugs.Of(ext[1:]) == strings.ToLower(ext[1:])
}
