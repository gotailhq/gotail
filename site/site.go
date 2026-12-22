// Package site serves the public website: pages, media files, the sitemap and robots.txt.
package site

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gotailhq/gotail/core/cache"
	"text/template/parse"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/core/seo"
)

// Handler serves public content.
type Handler struct {
	db         *gorm.DB
	pages      *page.Store
	mediaStore *media.Store
	staticDir  string
	baseURL    string
	// favicon answers /favicon.ico when the project has no icon of its own.
	favicon   []byte
	templates sync.Map // page template path -> *template.Template (cached, page parsed in)
	// layouts is not used.
	layouts sync.Map // directory -> *template.Template
	// redirects is nil when the project does not use them.
	redirects *redirect.Store
	// logger falls back to slog.Default when nil.
	logger *slog.Logger
	// roots caches the root page of each hostname: hostname -> *rootEntry.
	roots sync.Map
	// cache holds rendered pages, when the app has one.
	cache cache.Cache
}

// New builds the public site handler. staticDir is served at /static/. baseURL is the
// public origin used in the sitemap and robots.txt, such as "https://example.com".
func New(db *gorm.DB, pages *page.Store, mediaStore *media.Store, staticDir, baseURL string) *Handler {
	return &Handler{db: db, pages: pages, mediaStore: mediaStore, staticDir: staticDir, baseURL: baseURL}
}

// UseCache caches rendered pages in c.
func (h *Handler) UseCache(c cache.Cache) *Handler {
	h.cache = c
	return h
}

// WithRedirects serves redirects from store for paths without a live page.
func (h *Handler) WithRedirects(store *redirect.Store) *Handler {
	h.redirects = store
	return h
}

// UseFavicon sets the icon for /favicon.ico, unless the static directory has one.
func (h *Handler) UseFavicon(icon []byte) *Handler {
	h.favicon = icon
	return h
}

// Register mounts the public site on mux. Pages answer every path nothing else claims.
func (h *Handler) Register(mux *http.ServeMux) {
	h.RegisterAssets(mux)
	mux.HandleFunc("GET /sitemap.xml", h.sitemap)
	mux.HandleFunc("GET /robots.txt", h.robots)
	mux.HandleFunc("/", h.ServePage)
}

// RegisterAssets mounts only /media/, /static/ and /favicon.ico. A project without public
// pages still needs them: the admin's thumbnails come from /media/.
func (h *Handler) RegisterAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{path...}", h.serveMedia)
	mux.HandleFunc("GET /static/{path...}", h.serveStatic)
	mux.HandleFunc("GET /favicon.ico", h.serveFavicon)
}

func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	full, ok := h.staticFile(strings.TrimPrefix(r.PathValue("path"), "/"))
	if !ok {
		h.notFound(w, r)
		return
	}
	http.ServeFile(w, r, full)
}

// staticFile returns the full path of an existing file in the static directory. It
// refuses a path that leaves the directory.
func (h *Handler) staticFile(rel string) (string, bool) {
	root, err := filepath.Abs(h.staticDir)
	if err != nil {
		return "", false
	}
	full, err := filepath.Abs(filepath.Join(root, rel))
	if err != nil || !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return "", false
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		return "", false
	}
	return full, true
}

// serveFavicon serves the project's static/favicon.ico, or else the icon from UseFavicon.
func (h *Handler) serveFavicon(w http.ResponseWriter, r *http.Request) {
	if full, ok := h.staticFile("favicon.ico"); ok {
		http.ServeFile(w, r, full)
		return
	}
	if len(h.favicon) == 0 {
		h.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(h.favicon)
}

// ServePage serves the live page at the request URL. An app that mounts the site on its
// own router can use it as the fallback route.
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) { h.servePage(w, r) }

// servePage walks down from the site's root page to the requested one. A live page always
// wins over a redirect.
func (h *Handler) servePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	site, ok := h.siteRoot(ctx, r.Host)
	if !ok {
		h.notFound(w, r)
		return
	}
	path := site.path
	for _, seg := range strings.Split(strings.Trim(r.URL.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		path = path.ChildPath(seg)
	}
	base, err := h.pages.GetPageByPath(ctx, path)
	if err != nil || !base.Live {
		if h.serveRedirect(w, r, site.id) {
			return
		}
		h.notFound(w, r)
		return
	}
	obj, err := page.MaterializePage(ctx, h.db, base)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	// A type without a template has no public page: a 404, not a server error.
	templatePath := strings.TrimSpace(obj.TemplatePath())
	if templatePath == "" {
		h.notFound(w, r)
		return
	}
	t, err := h.pageTemplate(templatePath)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	key := h.pageKey(ctx, obj, templatePath)
	if body, ok := h.cachedPage(ctx, key); ok {
		writePage(w, body)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, pageTemplateName(templatePath), obj); err != nil {
		h.serverError(w, r, err)
		return
	}
	h.storePage(ctx, key, buf.Bytes())
	writePage(w, buf.Bytes())
}

// pageCacheTTL limits how long a rendered page is reused, because the key does not see
// changes to the snippets and settings that a template reads.
const pageCacheTTL = time.Minute

// pageKey identifies a rendered page by its content, template file and site stamp.
func (h *Handler) pageKey(ctx context.Context, obj page.PageInterface, templatePath string) string {
	content, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(content)
	modified := int64(0)
	if st, err := os.Stat(templatePath); err == nil {
		modified = st.ModTime().UnixNano()
	}
	return fmt.Sprintf("page:%x:%s:%d:%s", sum[:8], templatePath, modified, h.pages.SiteStamp(ctx))
}

// cachedPage returns a rendered page, or false to render it.
func (h *Handler) cachedPage(ctx context.Context, key string) ([]byte, bool) {
	if h.cache == nil || key == "" {
		return nil, false
	}
	body, ok, err := h.cache.Get(ctx, key)
	if err != nil || !ok {
		return nil, false
	}
	return body, true
}

func (h *Handler) storePage(ctx context.Context, key string, body []byte) {
	if h.cache == nil || key == "" {
		return
	}
	_ = h.cache.Set(ctx, key, body, pageCacheTTL)
}

func writePage(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// serveRedirect answers with the path's redirect, and reports whether there was one.
func (h *Handler) serveRedirect(w http.ResponseWriter, r *http.Request, siteID uint) bool {
	if h.redirects == nil || siteID == 0 {
		return false
	}
	res, ok := h.redirects.Resolve(r.Context(), siteID, r.URL.Path)
	if !ok {
		return false
	}
	target := res.Target()
	if target == "" {
		return false
	}
	status := http.StatusMovedPermanently
	if res.Temporary {
		status = http.StatusFound
	}
	http.Redirect(w, r, target, status)
	return true
}

// siteRoot returns the site for host, cached per hostname until SiteStamp changes.
func (h *Handler) siteRoot(ctx context.Context, host string) (rootEntryValue, bool) {
	key := strings.ToLower(strings.TrimSpace(host))
	if i := strings.IndexByte(key, ':'); i >= 0 {
		key = key[:i] // the port does not take part in matching
	}
	stamp := h.pages.SiteStamp(ctx)
	if cached, ok := h.roots.Load(key); ok {
		if e, stale := cached.(*rootEntry); !stale || e.stamp != stamp {
			h.roots.Delete(key)
		} else {
			return rootEntryValue{path: e.path, id: e.siteID, name: e.name}, e.path != ""
		}
	}
	resolved, err := h.toRootPath(ctx, host)
	if err != nil {
		return rootEntryValue{}, false
	}
	h.roots.Store(key, &rootEntry{stamp: stamp, path: resolved.path, siteID: resolved.id, name: resolved.name})
	return resolved, resolved.path != ""
}

// rootEntryValue is the site found for a host, with the path of its root page.
type rootEntryValue struct {
	path page.Ltree
	id   uint
	name string
}

// rootEntry is a cached rootEntryValue, with the stamp it was read at.
type rootEntry struct {
	stamp  string
	path   page.Ltree
	siteID uint
	name   string
}

// toRootPath looks up the site for host, without the cache.
func (h *Handler) toRootPath(ctx context.Context, host string) (rootEntryValue, error) {
	site, err := h.pages.FindSiteForRequest(ctx, host)
	if err != nil {
		return rootEntryValue{}, err
	}
	root, err := h.pages.GetPage(ctx, site.RootPageID)
	if err != nil || page.IsRoot(root) {
		// A site must point at a real page; the abstract root serves nothing.
		return rootEntryValue{}, page.ErrNotFound
	}
	return rootEntryValue{path: root.Path, id: site.ID, name: site.SiteName}, nil
}

// layoutSetName names the empty template that each set of templates starts from.
const layoutSetName = "…layouts…"

// pageTemplate returns the parsed template for a page's file and the files it extends. A
// file extends another by invoking it at its own top level:
//
//	{{define "title"}}{{.Title}}{{end}}{{template "layout.html" .}}
//
// Each file is parsed into its own copy of its parents, so its blocks never reach the
// other pages.
func (h *Handler) pageTemplate(path string) (*template.Template, error) {
	if t, ok := h.templates.Load(path); ok {
		return t.(*template.Template), nil
	}
	return h.prepareTemplate(path, map[string]bool{})
}

// prepareTemplate parses what path extends, then path itself, so that its blocks win.
func (h *Handler) prepareTemplate(path string, seen map[string]bool) (*template.Template, error) {
	if t, ok := h.templates.Load(path); ok {
		return t.(*template.Template), nil
	}
	if seen[path] {
		return nil, fmt.Errorf("site: template %s extends itself", path)
	}
	seen[path] = true
	defer delete(seen, path)

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)

	base := template.New(layoutSetName)
	if parent := extendsName(string(b)); parent != "" {
		dir := filepath.Dir(path)
		parentPath := filepath.Join(dir, parent)
		if _, err := os.Stat(parentPath); err != nil {
			// Try the name as written, in case it names a path of its own.
			parentPath = parent
		}
		prepared, err := h.prepareTemplate(parentPath, seen)
		if err != nil {
			return nil, err
		}
		if base, err = prepared.Clone(); err != nil {
			return nil, err
		}
	}
	t, err := base.New(name).Parse(string(b))
	if err != nil {
		return nil, err
	}
	h.templates.Store(path, t)
	return t, nil
}

// extendsName returns the template a file extends: the first one it invokes at its top
// level. A {{block}} parses as a {{template}} call too, so names that the file defines
// itself are skipped.
func extendsName(body string) string {
	parsed, err := template.New(layoutSetName).Parse(body)
	if err != nil || parsed.Tree == nil || parsed.Tree.Root == nil {
		// A file that does not parse is reported when it is parsed for real.
		return ""
	}
	declared := map[string]bool{}
	for _, other := range parsed.Templates() {
		declared[other.Name()] = true
	}
	return extendFrom(parsed.Tree.Root, declared)
}

// extendFrom returns the first template called in list that is not in declared. It does
// not look inside {{if}}, {{range}} or {{with}}.
func extendFrom(list *parse.ListNode, declared map[string]bool) string {
	if list == nil {
		return ""
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.TemplateNode:
			if !declared[n.Name] {
				return n.Name
			}
		case *parse.ListNode:
			if name := extendFrom(n, declared); name != "" {
				return name
			}
		}
	}
	return ""
}

// pageTemplateName is the name a page's template file has in its set.
func pageTemplateName(path string) string { return filepath.Base(path) }

// serveMedia serves a stored file by its storage path: images inline, other files as
// downloads. LocalBackend refuses a path that leaves its root.
func (h *Handler) serveMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimPrefix(r.PathValue("path"), "/")
	if path == "" {
		h.notFound(w, r)
		return
	}
	rc, err := h.mediaStore.Storage().Get(ctx, path)
	if err != nil {
		h.notFound(w, r)
		return
	}
	defer rc.Close()
	contentType := mimeForExt(filepath.Ext(path))
	w.Header().Set("Content-Type", contentType)
	// Uploads are untrusted: an SVG opened on its own would run its scripts on this
	// origin. The sandbox stops that and does not affect <img>.
	w.Header().Set("Content-Security-Policy", "sandbox")
	if !strings.HasPrefix(contentType, "image/") {
		w.Header().Set("Content-Disposition", attachment(h.mediaStore.DownloadNameForFile(ctx, path), filepath.Ext(path)))
	}
	// Not for long: once a file is deleted, another upload can take its name.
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
			w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, modified.UnixNano(), info.Size()))
		}
	}
	http.ServeContent(w, r, "", modified, file)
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

// sitemap lists the live pages under the default site's root.
func (h *Handler) sitemap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	site, err := h.pages.FindDefaultSite(ctx)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	root, err := h.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	pages, err := h.pages.AllLivePages(ctx)
	if err != nil {
		h.serverError(w, r, err)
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
		h.serverError(w, r, err)
		return
	}
	writeBody(w, http.StatusOK, "application/xml; charset=utf-8", xml)
}

func (h *Handler) robots(w http.ResponseWriter, r *http.Request) {
	body := fmt.Sprintf("User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", strings.TrimRight(h.baseURL, "/"))
	writeBody(w, http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}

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
