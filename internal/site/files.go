package site

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gotail.org/core/media"
)

// undated is the modification time of an embedded file, which has none of its own.
var undated = time.Unix(1, 0)

func embeddedName(path string) string { return filepath.ToSlash(filepath.Clean(path)) }

// packedIn returns the folders of embedded that are not on the disk as well.
func packedIn(embedded fs.FS) map[string]bool {
	packed := map[string]bool{}
	if embedded != nil {
		folders, _ := fs.ReadDir(embedded, ".")
		for _, folder := range folders {
			if _, err := os.Stat(folder.Name()); errors.Is(err, fs.ErrNotExist) {
				packed[folder.Name()] = true
			}
		}
	}
	return packed
}

// isPacked reports whether only the program has the folder of path. That is so on a server, where nothing changes until the next
// version. Where somebody works on the site the folder is there as well, and its files go first.
func (h *Handler) isPacked(path string) bool {
	folder, _, _ := strings.Cut(embeddedName(path), "/")
	return h.packed[folder]
}

// modTime is zero when there is no file at path.
func (h *Handler) modTime(path string) time.Time {
	var info fs.FileInfo
	err := fs.ErrNotExist
	if !h.isPacked(path) {
		info, err = os.Stat(path)
	}
	if err != nil && h.Embed != nil {
		info, err = fs.Stat(h.Embed, embeddedName(path))
	}
	if err != nil || info.IsDir() {
		return time.Time{}
	}
	return cmp.Or(info.ModTime(), undated)
}

func (h *Handler) readFile(path string) ([]byte, error) {
	if h.isPacked(path) {
		return fs.ReadFile(h.Embed, embeddedName(path))
	}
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
	if !filepath.IsLocal(name) || h.isPacked(h.StaticDir) {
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
	rc, path, isAway, err := h.openMedia(ctx, path)
	if err != nil && isAway && h.isInLibrary(ctx, path) {
		h.Logger.Error("gotail: site: the storage does not give out a file", "path", path, "error", err)
		http.Error(w, "This file cannot be read right now.", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		h.noFile(w, r)
		return
	}
	defer rc.Close()
	contentType := mimeForExt(filepath.Ext(path))
	w.Header().Set("Content-Type", contentType)
	// A file runs nothing and loads nothing, also when somebody opens an SVG by itself. An <img> does not care about this.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'; sandbox")
	if !strings.HasPrefix(contentType, "image/") {
		w.Header().Set("Content-Disposition", attachment(h.Media.DownloadNameForFile(ctx, path), filepath.Ext(path)))
	}
	// Not for long: once a file is gone for good, another upload can take its name.
	w.Header().Set("Cache-Control", "public, max-age=300")
	body := &watched{Reader: rc}
	if file, ok := rc.(io.ReadSeeker); ok {
		var modified time.Time
		if f, ok := rc.(interface{ Stat() (os.FileInfo, error) }); ok {
			if info, err := f.Stat(); err == nil {
				modified = info.ModTime()
				w.Header().Set("ETag", fileTag(info))
			}
		}
		if _, isOnDisk := rc.(*os.File); !isOnDisk { // which the system sends by itself
			file = struct {
				io.Reader
				io.Seeker
			}{body, file}
		}
		http.ServeContent(w, r, "", modified, file)
	} else {
		_, _ = io.Copy(w, body)
	}
	if body.err != nil && ctx.Err() != context.Canceled { // else the visitor has left
		h.Logger.Error("gotail: site: the storage has broken off in the middle of a file", "path", path, "error", body.err)
		// Or a browser would take what it has for the whole file. Gin goes on after the panic, but can send nothing any more.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Unix(1, 0))
		panic(http.ErrAbortHandler)
	}
}

// openMedia opens a stored file, and says where that is by now. Somebody may be moving it at this moment, so it looks several times, a little
// later each time: on Windows, a file that somebody is still reading is there and cannot be opened any more. isAway
// says that the storage does not give out the file, though it is there, or that it does not answer.
func (h *Handler) openMedia(ctx context.Context, path string) (file io.ReadCloser, now string, isAway bool, err error) {
	storage := h.Media.Storage()
	file, err = storage.Get(ctx, path)
	if err == nil || !utf8.ValidString(path) || strings.Contains(path, "\x00") { // which PostgreSQL would not look for
		return file, path, false, err
	}
	for try := range 8 {
		time.Sleep(time.Duration(try) * 5 * time.Millisecond)
		there, failed := storage.Exists(ctx, path)
		if failed != nil {
			return nil, path, true, err
		}
		if !there { // a copy whose file is gone, or an old address
			now, err := h.Media.NowAt(context.WithoutCancel(ctx), path) // the next visitor wants it as well
			if err != nil {
				return nil, path, false, err
			}
			path = now
		}
		if file, err = storage.Get(ctx, path); err == nil {
			return file, path, false, nil
		}
		isAway = there
	}
	return nil, path, isAway, err
}

// watched knows why the end of a file came too early.
type watched struct {
	io.Reader
	err error
}

func (w *watched) Read(p []byte) (n int, err error) {
	n, err = w.Reader.Read(p)
	if err != io.EOF {
		w.err = err
	}
	return n, err
}

// isInLibrary reports whether GoTail has stored a file at path.
func (h *Handler) isInLibrary(ctx context.Context, path string) bool {
	for _, table := range []string{media.ImageTable(), media.DocumentTable(), media.StoredRendition{}.TableName(), media.FormerFile{}.TableName()} {
		var n int64
		if h.DB.WithContext(ctx).Table(table).Where("file = ?", path).Count(&n); n > 0 {
			return true
		}
	}
	return false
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
