package site

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// undated is the modification time of an embedded file, which has none of its own.
var undated = time.Unix(1, 0)

func embeddedName(path string) string { return filepath.ToSlash(filepath.Clean(path)) }

// modTime is zero when there is no file at path.
func (h *Handler) modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil && h.Embed != nil {
		info, err = fs.Stat(h.Embed, embeddedName(path))
	}
	if err != nil || info.IsDir() {
		return time.Time{}
	}
	return cmp.Or(info.ModTime(), undated)
}

func (h *Handler) readFile(path string) ([]byte, error) {
	body, err := os.ReadFile(path)
	if err != nil && h.Embed != nil {
		if embedded, notThere := fs.ReadFile(h.Embed, embeddedName(path)); notThere == nil {
			return embedded, nil
		}
	}
	return body, err
}

func fileTag(info fs.FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size())
}

// serveStaticFile serves a file of the static directory, and reports whether there is one.
func (h *Handler) serveStaticFile(w http.ResponseWriter, r *http.Request, name string) bool {
	const askAgain = "no-cache" // or an edited style would show days later
	if full, info := h.staticFile(name); info != nil {
		w.Header().Set("Cache-Control", askAgain)
		w.Header().Set("ETag", fileTag(info))
		http.ServeFile(w, r, full)
		return true
	}
	if h.Embed == nil {
		return false
	}
	static, err := fs.Sub(h.Embed, embeddedName(h.StaticDir))
	if err != nil {
		return false
	}
	info, err := fs.Stat(static, name)
	if err != nil || info.IsDir() {
		return false
	}
	w.Header().Set("ETag", fileTag(info))
	if info.ModTime().IsZero() { // as in every embed.FS
		tag, ok := h.tags.Load(name)
		if !ok {
			body, err := fs.ReadFile(static, name)
			if err != nil {
				return false
			}
			tag, _ = h.tags.LoadOrStore(name, fmt.Sprintf(`"%x"`, sha256.Sum256(body)))
		}
		w.Header().Set("ETag", tag.(string))
	}
	w.Header().Set("Cache-Control", askAgain)
	http.ServeFileFS(w, r, static, name)
	return true
}
