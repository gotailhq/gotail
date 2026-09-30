// Package site serves the public website: live pages by
// URL path, media files, and SEO endpoints (sitemap/robots).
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
	// favicon answers /favicon.ico when the project has no icon of its own: the
	// admin's, passed in by the application. Nil means the path 404s.
	favicon   []byte
	templates sync.Map // page template path -> *template.Template (cached, page parsed in)
	// layouts caches the shared set of a template directory: its layouts and
	// partials, parsed once. Every page in that directory gets a copy of it with
	// the page parsed in, so one page's blocks never reach another page.
	layouts sync.Map // directory -> *template.Template
	// redirects answers for a path no live page serves. Nil means the project
	// does not use redirects, and the lookup is skipped entirely.
	redirects *redirect.Store
	// logger reports what a response cannot: a 500 whose cause the visitor never
	// sees, a page template that does not parse. Nil logs to the standard logger.
	logger *slog.Logger
	// roots caches the site → root page resolution per request hostname:
	// hostname -> *rootEntry. Entries expire when page.Store.SiteStamp
	// changes, so editing a site in the admin takes effect on the next request.
	roots sync.Map
	// cache holds rendered pages, when the app has one.
	cache cache.Cache
}

// New builds the public site handler. staticDir is the on-disk directory of
// the project's static assets, served at /static/*; baseURL is the public
// origin used for sitemap URLs (e.g. "https://example.com").
func New(db *gorm.DB, pages *page.Store, mediaStore *media.Store, staticDir, baseURL string) *Handler {
	return &Handler{db: db, pages: pages, mediaStore: mediaStore, staticDir: staticDir, baseURL: baseURL}
}

// WithRedirects makes the handler serve redirects for paths no live page
// answers. Without one it does not consult any: a project with redirects turned
// off pays nothing for the feature, not a query that returns nothing.
// UseCache caches rendered pages in c. A miss and a failure both mean the page is
// rendered again.
func (h *Handler) UseCache(c cache.Cache) *Handler {
	h.cache = c
	return h
}

func (h *Handler) WithRedirects(store *redirect.Store) *Handler {
	h.redirects = store
	return h
}

// UseFavicon is the icon the site answers /favicon.ico with when the project has
// none in its static directory. Left unset, the path is a 404 like any other.
func (h *Handler) UseFavicon(icon []byte) *Handler {
	h.favicon = icon
	return h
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
// media at /media/*, the project's static directory at /static/*, and the icon
// browsers ask for on every site they visit at /favicon.ico. None is a
// catch-all, so they coexist with an application's own routes and with the
// admin's.
//
// They stay served even when no page type renders a public page: the admin's
// media library points its thumbnails at /media/*, and a project's own
// handlers and templates reference /static/*. The SEO endpoints are not here —
// a sitemap describes pages — and neither is page serving.
func (h *Handler) RegisterAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{path...}", h.serveMedia)
	mux.HandleFunc("GET /static/{path...}", h.serveStatic)
	// Answered here rather than by page serving: a browser asks for it on every
	// site it visits, and without a route the request reaches the page and redirect
	// lookups, logs a miss in each and ends in a 404.
	mux.HandleFunc("GET /favicon.ico", h.serveFavicon)
}

// serveStatic serves a file from the project's static directory (e.g.
// /static/style.css -> <staticDir>/style.css). Paths that escape the
// directory are rejected with 404.
func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	full, ok := h.staticFile(strings.TrimPrefix(r.PathValue("path"), "/"))
	if !ok {
		h.notFound(w, r)
		return
	}
	http.ServeFile(w, r, full)
}

// staticFile resolves a path inside the project's static directory, reporting
// whether it is a file that exists there. A path that escapes the directory is
// not one.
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

// serveFavicon answers the icon a browser asks for on every site it visits. The
// project's own static/favicon.ico wins; otherwise the application's, which is the
// admin's icon unless a project hands over another.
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

// ServePage serves the live page at the request URL. It is exported because it
// is the site's fallback route: an application that mounts the site under its
// own router can point its catch-all here.
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) { h.servePage(w, r) }

// servePage resolves the live page at the request URL and serves its HTML
// template file, executed with the page as data. The site for the request
// host is found first; the URL is resolved by walking down from that site's
// root page (an empty path serves the root page itself).
//
// A path that resolves to nothing is not automatically a 404: a redirect may
// answer for it, which is the whole reason the table exists — an old URL that
// should still take a visitor somewhere. The page is looked up first, so a live
// page always beats a redirect (and the admin refuses to create the collision in
// the first place).
//
// The site → root page lookup is cached per hostname (see siteRoot), because
// it is the same answer for every request to that host; a site or root page
// changed in the admin is picked up on the next request.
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
	// A type with no template is not servable: it is managed in the admin and
	// read by the project's own code, and its content reaches the public
	// through that code rather than through a URL. This is a 404, not a 500 —
	// nothing is broken, the page simply has no public rendering. It has to be
	// answered before the template file is read, because reading an empty path
	// is what used to turn this into a server error.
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

// pageCacheTTL bounds how long a rendered page is reused. It is the backstop for
// what the key cannot see: a layout, a snippet or a setting the template reads
// changes no page row.
const pageCacheTTL = time.Minute

// pageKey identifies one rendered page: the page as it is now, the template file
// it was rendered with, and the site stamp. The page is hashed rather than read
// from a column, so any change to it produces a new key.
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

// storePage keeps a rendered page.
func (h *Handler) storePage(ctx context.Context, key string, body []byte) {
	if h.cache == nil || key == "" {
		return
	}
	_ = h.cache.Set(ctx, key, body, pageCacheTTL)
}

// writePage writes a rendered page and its content type.
func writePage(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// serveRedirect answers the request with a redirect when the path has one, and
// reports whether it did. The status code is the redirect's own: 301 for a
// permanent move, which clients and crawlers are entitled to remember, 302 for a
// temporary one, which they are not.
//
// A path with no redirect, one that leads to a page which is gone, and one that
// loops all land in the same place — the 404 the caller was about to serve — so a
// broken redirect degrades instead of failing the request.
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
	// A relative Location is what the standard library expects and what a
	// client resolves against the request; an absolute URL passes through.
	http.Redirect(w, r, target, status)
	return true
}

// siteRoot resolves the materialized path of the page serving / for host. The
// answer is cached per hostname, because it is the same for every request; a
// site edited in the admin bumps page.Store.SiteStamp, which expires the
// entry, so the cache cannot outlive the data it was derived from.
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

// rootEntryValue is the resolved answer for one host: the path its root page
// lives at, the site it belongs to, and the site's name. The redirect a request
// resolves to is stored per site, and the error pages name the site.
type rootEntryValue struct {
	path page.Ltree
	id   uint
	name string
}

// rootEntry is one cached host -> root path resolution, tagged with the
// stamp it was read at.
type rootEntry struct {
	stamp  string
	path   page.Ltree
	siteID uint
	name   string
}

// toRootPath looks the site up and returns its root page's path.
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

// templateHead is the set of templates a page template extends: the files it
// asks for by name, so a page extending section.html gets layout.html too.
const layoutSetName = "…layouts…"

// pageTemplate prepares the template for one page template file, following the
// chain of templates it extends.
//
// A page names the template it extends and the file answers, so a page is never
// tied to one layout file and a project can layer them:
//
//	layout.html:    <title>{{block "title" .}}{{.Title}}{{end}}</title>
//	section.html:   {{define "title"}}Blog — {{.Title}}{{end}}{{template "layout.html" .}}
//	article.html:   {{define "title"}}{{.Title}} — Blog{{end}}{{template "section.html" .}}
//
// Each file is prepared on its own, into a copy of the templates it extends, so
// one file's blocks reach its children and nothing else. Parsing a directory
// into one set would give every page every other page's blocks.
func (h *Handler) pageTemplate(path string) (*template.Template, error) {
	if t, ok := h.templates.Load(path); ok {
		return t.(*template.Template), nil
	}
	return h.prepareTemplate(path, map[string]bool{})
}

// prepareTemplate builds the template for one file: the files it extends, then
// the file itself parsed last so its definitions are the ones that win.
func (h *Handler) prepareTemplate(path string, seen map[string]bool) (*template.Template, error) {
	if t, ok := h.templates.Load(path); ok {
		return t.(*template.Template), nil
	}
	// A file that extends itself would recurse forever; a project that did it
	// gets an error naming the file rather than a hang.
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

	// The parent, if this file asks for one: the template it invokes at its own
	// top level. A template invoked inside a {{define}} or {{block}} is a partial
	// being pulled in, not a parent being extended.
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

// extendsName answers the template a file extends: the name in the first
// {{template "..."}} action at the file's own top level.
//
// The file is parsed to answer it, because the tree keeps apart what the text
// does not. A {{block}} is desugared into a definition plus a call — the same
// node as a {{template}} — so the two are told apart by their names: a block's
// name is defined by the file that invokes it, and a parent's is not. A
// {{template}} nested inside a {{define}} or a {{block}} is a partial being
// pulled in, and is not at the file's own top level.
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

// extendFrom walks a node list for the first template call that extends another
// file, stepping into the file's own control flow but never into a nested
// template body.
func extendFrom(list *parse.ListNode, declared map[string]bool) string {
	if list == nil {
		return ""
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.TemplateNode:
			// A block is invoked under a name this file declares; anything else is
			// another file being asked to render this one.
			if !declared[n.Name] {
				return n.Name
			}
		case *parse.ListNode:
			// Control flow: the same body, one level in.
			if name := extendFrom(n, declared); name != "" {
				return name
			}
		}
	}
	return ""
}

// pageTemplateName answers the name a page's template file has inside the set:
// its file name, which is how the loader names every file it parses.
func pageTemplateName(path string) string { return filepath.Base(path) }

// serveMedia streams a stored media file. Images are served inline; documents
// (non-image files) are served as downloads, named by the record.
//
// The URL is the storage path: /media/images/original/team-photo-1a2b3c4d.jpg
// names exactly that file. Nothing is parsed out of the request and no path is
// assembled from it, so there is no rule here that could disagree with what is on
// disk — the request either names a stored file or it is a 404. The storage layer
// still refuses any path that escapes its root (see LocalBackend.safePath), which
// is the guard that matters for a public route.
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
	mime := mimeForExt(filepath.Ext(path))
	w.Header().Set("Content-Type", mime)
	// Whatever was uploaded is data, and never a page of this site. An SVG is a
	// document as much as an image: opened on its own it runs its own scripts,
	// on this origin and with the visitor's session. Sandboxing the response
	// means the browser treats it as untrusted content — no scripts, no forms,
	// no same-origin access — while <img> rendering is untouched, so an icon is
	// still an icon. It also covers a file whose extension lies about its
	// contents, which is the same hole by another route.
	w.Header().Set("Content-Security-Policy", "sandbox")
	if !strings.HasPrefix(mime, "image/") {
		if fn := attachmentFilename(h.mediaStore.DownloadNameForFile(ctx, path), filepath.Ext(path)); fn != "" {
			w.Header().Set("Content-Disposition", `attachment; filename="`+fn+`"`)
		}
	}
	// The stored name is the content address, so the body behind a URL never
	// changes: a client may keep it for as long as it likes.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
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

// robots renders a minimal robots.txt.
func (h *Handler) robots(w http.ResponseWriter, r *http.Request) {
	body := fmt.Sprintf("User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", strings.TrimRight(h.baseURL, "/"))
	writeBody(w, http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}

// The error responses live in errors.go: a 404 and a 500 are served from the
// project's error page when it has one, and from the plain line when it does not.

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
