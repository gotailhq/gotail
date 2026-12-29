package site

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gotail.org/core/media"
	"gotail.org/internal/lookup"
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

// RegisterAssets mounts the files alone. The admin needs them in a project without pages too.
func (h *Handler) RegisterAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{path...}", h.serveMedia)
	mux.HandleFunc("GET /static/{path...}", h.serveStatic)
	mux.HandleFunc("GET /favicon.ico", h.serveFavicon)
}

func (h *Handler) serveFavicon(w http.ResponseWriter, r *http.Request) {
	if h.serveStaticFile(w, r, "favicon.ico") {
		return
	}
	if len(h.Favicon) == 0 {
		h.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(h.Favicon)
}

func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	if !h.serveStaticFile(w, r, strings.TrimPrefix(r.PathValue("path"), "/")) {
		h.noFile(w, r)
	}
}

// noFile is for a file that is not there. Somebody may have made a redirect for it.
func (h *Handler) noFile(w http.ResponseWriter, r *http.Request) {
	if site, err := h.site(r); err != nil || !h.serveRedirect(w, r, site.ID) {
		h.notFound(w, r)
	}
}

// staticFile is the full path of a file in the static directory. It refuses any other path.
func (h *Handler) staticFile(name string) (string, fs.FileInfo) {
	if !filepath.IsLocal(name) {
		return "", nil
	}
	full := filepath.Join(h.StaticDir, name)
	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		return full, info
	}
	return "", nil
}

// serveMedia serves a stored file: images inline, all others as downloads.
func (h *Handler) serveMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimPrefix(r.PathValue("path"), "/")
	if path == "" || media.InTrash(path) {
		h.noFile(w, r)
		return
	}
	rc, err := h.Media.Storage().Get(ctx, path)
	if err != nil {
		rc, err = h.makeAgain(ctx, path)
	}
	if err != nil {
		h.noFile(w, r)
		return
	}
	defer rc.Close()
	contentType := mimeForExt(filepath.Ext(path))
	w.Header().Set("Content-Type", contentType)
	// An uploaded SVG could run scripts on this origin. The sandbox stops that, not an <img>.
	w.Header().Set("Content-Security-Policy", "sandbox")
	if !strings.HasPrefix(contentType, "image/") {
		w.Header().Set("Content-Disposition", attachment(h.Media.DownloadNameForFile(ctx, path), filepath.Ext(path)))
	}
	// Not for long: once a file is gone for good, another upload can take its name.
	w.Header().Set("Cache-Control", "public, max-age=300")
	file, ok := rc.(io.ReadSeeker)
	if !ok {
		_, _ = io.Copy(w, rc)
		return
	}
	var modified time.Time
	if f, ok := rc.(interface{ Stat() (os.FileInfo, error) }); ok {
		if info, err := f.Stat(); err == nil {
			modified = info.ModTime()
			w.Header().Set("ETag", fileTag(info))
		}
	}
	http.ServeContent(w, r, "", modified, file)
}

// makeAgain opens a copy of a picture whose file is gone. It makes only what was made before, and not whatever size
// somebody writes into an address.
func (h *Handler) makeAgain(ctx context.Context, path string) (io.ReadCloser, error) {
	ctx = context.WithoutCancel(ctx) // the next visitor wants it as well
	var lost media.StoredRendition
	if err := lookup.First(h.DB.WithContext(ctx).Where("file = ?", path), &lost); err != nil {
		return nil, err
	}
	filter, _, _ := strings.Cut(lost.FilterSpec, "@") // the rest is the focal point
	made, err := h.Media.MakeRendition(ctx, lost.ImageID, filter)
	if err != nil {
		return nil, err
	}
	return h.Media.Storage().Get(ctx, made.File)
}

// attachment is the Content-Disposition of a download whose name ends in ext.
func attachment(name, ext string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "attachment"
	}
	if !strings.EqualFold(filepath.Ext(name), ext) {
		name += ext
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func mimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".ppt":
		return "application/vnd.ms-powerpoint"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".rtf":
		return "application/rtf"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".md":
		return "text/markdown"
	case ".csv":
		return "text/csv"
	case ".zip":
		return "application/zip"
	default:
		return "application/octet-stream"
	}
}
