// Package site serves the public website: live pages by
// URL path, media files, and SEO endpoints (sitemap/robots).
package site

import (
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/seo"
)

// Handler serves public content.
type Handler struct {
	db         *gorm.DB
	pages      *page.Store
	mediaStore *media.Store
	staticDir  string
	baseURL    string
	templates  sync.Map // path -> *template.Template (cached parsed templates)
	// roots caches the site → root page resolution per request hostname:
	// hostname -> *rootEntry. Entries expire when page.Store.SiteVersion
	// changes, so editing a site in the admin takes effect on the next request.
	roots sync.Map
}

// New builds the public site handler. staticDir is the on-disk directory of
// the project's static assets, served at /static/*; baseURL is the public
// origin used for sitemap URLs (e.g. "https://example.com").
func New(db *gorm.DB, pages *page.Store, mediaStore *media.Store, staticDir, baseURL string) *Handler {
	return &Handler{db: db, pages: pages, mediaStore: mediaStore, staticDir: staticDir, baseURL: baseURL}
}

// Register mounts the public routes on mux: media and static files, the SEO
// endpoints, and page serving for everything else — any path nothing else
// claims is a page URL. More specific patterns (the admin's /admin/, media
// above) win over it, so "/" only sees what is left.
//
// It is RegisterAssets plus page serving. A project that renders no public
// pages — every registered page type leaves TemplatePath empty, so its content
// is served by its own JSON API instead — mounts only RegisterAssets and keeps
// the root path for its own routes: a catch-all here would answer for /api/...
// with a 404 from the page lookup.
func (h *Handler) Register(mux *http.ServeMux) {
	h.RegisterAssets(mux)
	mux.HandleFunc("GET /sitemap.xml", h.sitemap)
	mux.HandleFunc("GET /robots.txt", h.robots)
	mux.HandleFunc("/", h.ServePage)
}

// RegisterAssets mounts the routes that serve files rather than pages: stored
// media at /media/* and the project's static directory at /static/*. Neither
// is a catch-all, so they coexist with an application's own routes and with
// the admin's.
//
// They stay served even when no page type renders a public page: the admin's
// media library points its thumbnails at /media/*, and a project's own
// handlers and templates reference /static/*. The SEO endpoints are not here —
// a sitemap describes pages — and neither is page serving.
func (h *Handler) RegisterAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{path...}", h.serveMedia)
	mux.HandleFunc("GET /static/{path...}", h.serveStatic)
}

// serveStatic serves a file from the project's static directory (e.g.
// /static/style.css -> <staticDir>/style.css). Paths that escape the
// directory are rejected with 404.
func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.PathValue("path"), "/")
	root, err := filepath.Abs(h.staticDir)
	if err != nil {
		h.serverError(w)
		return
	}
	full, err := filepath.Abs(filepath.Join(root, rel))
	if err != nil || !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		h.notFound(w)
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		h.notFound(w)
		return
	}
	http.ServeFile(w, r, full)
}

// ServePage serves the live page at the request URL. It is exported because it
// is the site's fallback route: an application that mounts the site under its
// own router can point its catch-all here.
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) { h.servePage(w, r) }

// servePage resolves the live page at the request URL and serves its HTML
// template file, executed with the page as data. The site for the request
// host is found first; the URL is resolved by walking down from that site's
// root page (an empty path serves the root page itself).
//
// The site → root page lookup is cached per hostname (see siteRoot), because
// it is the same answer for every request to that host; a site or root page
// changed in the admin is picked up on the next request.
func (h *Handler) servePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rootPath, ok := h.siteRoot(ctx, r.Host)
	if !ok {
		h.notFound(w)
		return
	}
	path := rootPath
	for _, seg := range strings.Split(strings.Trim(r.URL.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		path = path.ChildPath(seg)
	}
	base, err := h.pages.GetPageByPath(ctx, path)
	if err != nil || !base.Live {
		h.notFound(w)
		return
	}
	obj, err := page.MaterializePage(ctx, h.db, base)
	if err != nil {
		h.serverError(w)
		return
	}
	// A type with no template is not servable: it is managed in the admin and
	// read by the project's own code, and its content reaches the public
	// through that code rather than through a URL. This is a 404, not a 500 —
	// nothing is broken, the page simply has no public rendering. It has to be
	// answered before the template file is read, because reading an empty path
	// is what used to turn this into a server error.
	templatePath := strings.TrimSpace(obj.TemplatePath())
	if templatePath == "" {
		h.notFound(w)
		return
	}
	t, err := h.pageTemplate(templatePath)
	if err != nil {
		h.serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := t.Execute(w, obj); err != nil {
		h.serverError(w)
	}
}

// siteRoot resolves the materialized path of the page serving / for host. The
// answer is cached per hostname, because it is the same for every request; a
// site edited in the admin bumps page.Store.SiteVersion, which expires the
// entry, so the cache cannot outlive the data it was derived from.
func (h *Handler) siteRoot(ctx context.Context, host string) (page.Ltree, bool) {
	key := strings.ToLower(strings.TrimSpace(host))
	if i := strings.IndexByte(key, ':'); i >= 0 {
		key = key[:i] // the port does not take part in matching
	}
	version := h.pages.SiteVersion()
	if cached, ok := h.roots.Load(key); ok {
		if e, stale := cached.(*rootEntry); !stale || e.version != version {
			h.roots.Delete(key)
		} else {
			return e.path, e.path != ""
		}
	}
	root, err := h.toRootPath(ctx, host)
	if err != nil {
		return "", false
	}
	h.roots.Store(key, &rootEntry{version: version, path: root})
	return root, root != ""
}

// rootEntry is one cached host -> root path resolution, tagged with the
// SiteVersion it was read at.
type rootEntry struct {
	version int64
	path    page.Ltree
}

// toRootPath looks the site up and returns its root page's path.
func (h *Handler) toRootPath(ctx context.Context, host string) (page.Ltree, error) {
	site, err := h.pages.FindSiteForRequest(ctx, host)
	if err != nil {
		return "", err
	}
	root, err := h.pages.GetPage(ctx, site.RootPageID)
	if err != nil || page.IsRoot(root) {
		// A site must point at a real page; the abstract root serves nothing.
		return "", page.ErrNotFound
	}
	return root.Path, nil
}

// pageTemplate loads and caches the page's HTML template file (resolved
// relative to the working directory).
func (h *Handler) pageTemplate(path string) (*template.Template, error) {
	if t, ok := h.templates.Load(path); ok {
		return t.(*template.Template), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := template.New(path).Parse(string(b))
	if err != nil {
		return nil, err
	}
	h.templates.Store(path, t)
	return t, nil
}

// serveMedia streams a stored media file. Images are served inline; documents
// (non-image files) are served as downloads with the record's title as the
// suggested file name.
func (h *Handler) serveMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimPrefix(r.PathValue("path"), "/")
	if path == "" {
		h.notFound(w)
		return
	}
	rc, err := h.mediaStore.Storage().Get(ctx, path)
	if err != nil {
		h.notFound(w)
		return
	}
	defer rc.Close()
	mime := mimeForExt(filepath.Ext(path))
	w.Header().Set("Content-Type", mime)
	if !strings.HasPrefix(mime, "image/") {
		if fn := attachmentFilename(h.mediaStore.TitleForFile(ctx, path), filepath.Ext(path)); fn != "" {
			w.Header().Set("Content-Disposition", `attachment; filename="`+fn+`"`)
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// attachmentFilename builds a safe Content-Disposition filename from the
// record title and the stored file's extension.
func attachmentFilename(title, ext string) string {
	name := strings.TrimSpace(title)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, `"`, "_")
	return name + ext
}

// sitemap renders the XML sitemap of all live pages under the default site's
// root, with URLs relative to that root.
func (h *Handler) sitemap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	site, err := h.pages.FindDefaultSite(ctx)
	if err != nil {
		h.serverError(w)
		return
	}
	root, err := h.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		h.serverError(w)
		return
	}
	pages, err := h.pages.AllLivePages(ctx)
	if err != nil {
		h.serverError(w)
		return
	}
	entries := make([]seo.SitemapEntry, 0, len(pages))
	for _, p := range pages {
		if urlPath := page.RelativeURL(root.Path, p.Path); urlPath != "" {
			entries = append(entries, seo.SitemapEntry{
				URLPath: strings.TrimPrefix(urlPath, "/"),
				LastMod: p.UpdatedAt,
				NoIndex: p.NoIndex,
			})
		}
	}
	xml, err := seo.SitemapXML(seo.SitemapFromPages(h.baseURL, entries))
	if err != nil {
		h.serverError(w)
		return
	}
	writeBody(w, http.StatusOK, "application/xml; charset=utf-8", xml)
}

// robots renders a minimal robots.txt.
func (h *Handler) robots(w http.ResponseWriter, r *http.Request) {
	body := fmt.Sprintf("User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", strings.TrimRight(h.baseURL, "/"))
	writeBody(w, http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}

func (h *Handler) notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("404 Not Found\n"))
}

func (h *Handler) serverError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte("500 Internal Server Error\n"))
}

// writeBody writes a response body with its content type.
func writeBody(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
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
