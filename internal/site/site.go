// Package site serves the public website: pages, media files, the sitemap and robots.txt.
package site

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/streamfield"
)

// Options is what the public site works with. Only the first three have to be set.
type Options struct {
	DB        *gorm.DB
	Pages     *page.Store
	Media     *media.Store
	StaticDir string           // served at /static/
	Embed     fs.FS            // templates and static files that are not on the disk
	Funcs     template.FuncMap // for every template
	Favicon   []byte           // for /favicon.ico, unless the static directory has one
	Redirects *redirect.Store  // for paths without a live page
	Cache     cache.Cache
	Logger    *slog.Logger // for failures that a visitor is not told about; nil means slog.Default
	Visits    func(r *http.Request, site page.SiteTree) Visit
}

// Handler serves public content.
type Handler struct {
	Options
	templates sync.Map // page template path -> *pageSet
	tags      sync.Map // name of an embedded static file -> its ETag
	parts     sync.Map // path of a template that a block or snippet asked for
	partsAt   atomic.Pointer[partsState]
}

func New(o Options) *Handler {
	template.New("").Funcs(o.Funcs) // panics now, and not when a visitor comes
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{Options: o}
}

// Register mounts the public site on mux. Pages answer every path nothing else claims.
func (h *Handler) Register(mux *http.ServeMux) {
	h.RegisterAssets(mux)
	mux.HandleFunc("GET /sitemap.xml", h.sitemap)
	mux.HandleFunc("GET /robots.txt", h.robots)
	mux.HandleFunc("/", h.ServePage)
}

// ServePage answers with the live page at the URL, or else with a redirect. It can be the
// fallback route of your own router.
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) {
	if contentType, token, ok := page.PreviewAsked(r.URL); ok {
		if _, known := page.LookupPageType(contentType); known && h.servePreview(w, r, contentType, token) {
			return
		}
	}
	asked, ctx := r, context.WithoutCancel(r.Context())
	r = r.WithContext(ctx)
	site, err := h.site(r)
	if err != nil {
		h.failed(w, r, err)
		return
	}
	base, err := h.Pages.GetPageByPath(ctx, site.RootPath.PathForURL(r.URL.Path))
	if err != nil && !errors.Is(err, page.ErrNotFound) {
		h.serverError(w, r, err)
		return
	}
	if err != nil || !base.Live {
		if h.serveRedirect(w, r, site.ID) {
			return
		}
		h.notFound(w, r)
		return
	}
	obj, err := page.MaterializePage(ctx, h.DB, base)
	if errors.Is(err, page.ErrUnknownType) {
		h.notFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	visit := h.visit(asked, site)
	streamfield.Bind(visit.In(page.Showing(context.Background(), base.ID)), obj)
	if !page.HasPublicTemplate(obj) {
		h.notFound(w, r)
		return
	}
	answer := visit.Answer(obj, r.Method)
	if answer == nil {
		allowed := "GET, HEAD"
		if visit.Answer(obj, http.MethodPost) != nil {
			allowed += ", POST"
		}
		w.Header().Set("Allow", allowed)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		if err := fromSameSite(asked, site); err != nil {
			h.Logger.Warn("gotail: site: a form was refused", "path", asked.URL.Path, "origin", asked.Header.Get("Origin"), "error", err)
			http.Error(w, "This form was sent from another site.", http.StatusForbidden)
			return
		}
		if limit := h.Media.MaxUploadSize(); limit > 0 {
			if asked.ContentLength > limit {
				_, _ = io.Copy(io.Discard, io.LimitReader(asked.Body, 16*limit)) // a browser sends it all before it listens
				http.Error(w, "This form is too large.", http.StatusRequestEntityTooLarge)
				return
			}
			asked.Body = http.MaxBytesReader(w, asked.Body, limit)
		}
	}
	h.writeAnswer(w, asked, site, obj, visit, answer)
}

// writeAnswer sends what a page answers: its template, or what an http.Handler does instead.
func (h *Handler) writeAnswer(w http.ResponseWriter, r *http.Request, site page.SiteTree, p page.PageInterface, visit Visit, answer func() (any, error)) {
	ctx := context.WithoutCancel(r.Context()) // the next visitor gets the page from the cache
	var tmpl *pageSet
	var key string
	if path := strings.TrimSpace(p.TemplatePath()); path != "" {
		var err error
		if tmpl, err = h.pageTemplate(path); err != nil {
			h.serverError(w, r, err)
			return
		}
		if r.Method != http.MethodPost && !page.IsPreview(ctx) {
			key = h.pageKey(ctx, p, tmpl, site)
		}
	}
	if body, who, ok := h.cachedPage(r, key); ok {
		writePage(w, http.StatusOK, body, who)
		return
	}
	data, err := answer()
	if err != nil {
		h.failed(w, r, fmt.Errorf("%s: %w", p.ContentType(), err))
		return
	}
	if own, ok := data.(http.Handler); ok {
		own.ServeHTTP(w, r)
		return
	}
	if tmpl == nil {
		h.serverError(w, r, fmt.Errorf("%s has no template, and it returned %T instead of an http.Handler", p.ContentType(), data))
		return
	}
	body, err := tmpl.render(data)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	who := visit.Audience()
	if r.Method == http.MethodPost {
		who = OneVisitor
	}
	h.storePage(ctx, key, body, who)
	writePage(w, http.StatusOK, body, who)
}

// pageCacheTTL is for what code changes in the database, which the key does not see.
const pageCacheTTL = time.Minute

// pageKey identifies a rendered page by its site, content, template files and site stamp.
func (h *Handler) pageKey(ctx context.Context, obj page.PageInterface, tmpl *pageSet, site page.SiteTree) string {
	content, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append(content, h.partsStamp()...))
	return fmt.Sprintf("page:%d:%x:%s:%s", site.ID, sum[:8], tmpl.stamp, h.Pages.SiteStamp(ctx))
}

func (h *Handler) cachedPage(r *http.Request, key string) ([]byte, Audience, bool) {
	if h.Cache == nil || key == "" {
		return nil, Everybody, false
	}
	keptFor := []Audience{Everybody}
	if _, err := r.Cookie(auth.SessionCookieName); err != nil {
		keptFor = append(keptFor, SignedOut)
	}
	for _, who := range keptFor {
		if body, ok, err := h.Cache.Get(r.Context(), who.key(key)); ok && err == nil {
			return body, who, true
		}
	}
	return nil, Everybody, false
}

func (h *Handler) storePage(ctx context.Context, key string, body []byte, who Audience) {
	if h.Cache == nil || key == "" || who > SignedOut {
		return
	}
	_ = h.Cache.Set(ctx, who.key(key), body, pageCacheTTL)
}

func writePage(w http.ResponseWriter, status int, body []byte, who Audience) {
	if who > SignedOut {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	if who != Everybody {
		w.Header().Add("Vary", "Cookie")
	}
	writeBody(w, status, "text/html; charset=utf-8", body)
}

var sameOrigin http.CrossOriginProtection

// fromSameSite refuses the forms of other sites, also behind a proxy that changes the host.
func fromSameSite(r *http.Request, site page.SiteTree) error {
	if origin := r.Header.Get("Origin"); origin != "" && strings.HasPrefix(site.Origin+"/", origin+"/") {
		return nil
	}
	return sameOrigin.Check(r)
}

func (h *Handler) serveRedirect(w http.ResponseWriter, r *http.Request, siteID uint) bool {
	if h.Redirects == nil || siteID == 0 {
		return false
	}
	res, ok := h.Redirects.Resolve(r.Context(), siteID, r.URL.EscapedPath())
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

// site returns the site that answers a request, or page.ErrNotFound when none does.
func (h *Handler) site(r *http.Request) (page.SiteTree, error) {
	site, err := h.Pages.SiteForHost(r.Context(), r.Host)
	if errors.Is(err, page.ErrNoSite) || err == nil && (site.RootPath == "" || site.RootPath == page.RootPath) {
		return site, page.ErrNotFound
	}
	return site, err
}

// failed answers 404 when something was not found, and 500 for any other error.
func (h *Handler) failed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, page.ErrNotFound) {
		h.notFound(w, r)
		return
	}
	h.serverError(w, r, err)
}

func writeBody(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
