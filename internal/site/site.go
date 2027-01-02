// Package site serves the public website: pages, media files, the sitemap and robots.txt.
package site

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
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
	"gotail.org/internal/httpstatus"
	"gotail.org/internal/inside"
	"gotail.org/internal/sameorigin"
	"gotail.org/internal/together"
)

// Options is what the public site works with. Only the first three have to be set.
type Options struct {
	DB        *gorm.DB
	Pages     *page.Store
	Media     *media.Store
	StaticDir string           // served at /static/
	Embed     fs.FS            // templates and static files that the program has with it
	Funcs     template.FuncMap // for every template
	Favicon   []byte           // for /favicon.ico, unless the static directory has one
	Redirects bool             // for paths without a live page
	Cache     cache.Cache
	Logger    *slog.Logger // for failures that a visitor is not told about; nil means slog.Default
	Visits    func(r *http.Request, site page.SiteTree) Visit
}

// Handler serves public content.
type Handler struct {
	Options
	packed    map[string]bool // see isPacked
	templates sync.Map        // templateFile -> *pageSet
	tags      sync.Map        // name of an embedded static file -> its ETag
	parts     sync.Map        // the templateFile that a block or snippet asked for
	partsAt   atomic.Pointer[partsState]
	turns     turns
	changes   atomic.Int64 // see page.Store.Visited
	fresh     chan address // see BeFirst
	front     struct {     // see frontHasMoved
		sync.Mutex
		lookedAt time.Time
	}
}

func New(o Options) *Handler {
	template.New("").Funcs(o.Funcs) // panics now, and not when a visitor comes
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{Options: o, packed: packedIn(o.Embed), fresh: make(chan address, 100)}
}

// Register mounts the public site on mux. Pages answer every path nothing else claims.
func (h *Handler) Register(mux *http.ServeMux) {
	h.warnOfBlocks()
	h.RegisterAssets(mux)
	mux.HandleFunc("GET /sitemap.xml", h.sitemap)
	mux.HandleFunc("GET /robots.txt", h.robots)
	mux.HandleFunc("/", h.ServePage)
}

// ServePage answers with the live page at the URL, or else with a redirect. It can be the
// fallback route of your own router.
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) {
	answer := &httpstatus.Recorder{ResponseWriter: w}
	defer func() { // the code of the project may panic anywhere, such as a hook of a model
		if v := recover(); v != nil && (v == http.ErrAbortHandler || answer.HasAnswered()) {
			panic(v)
		} else if v != nil {
			defer func() {
				if recover() != nil { // the page for errors needs the same thing
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				}
			}()
			h.serverError(w, r.WithContext(context.WithoutCancel(r.Context())), fmt.Errorf("panic: %v\n%s", v, debug.Stack())) // also when the visitor has left
		}
	}()
	h.servePage(answer, r)
}

func (h *Handler) servePage(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Path) > page.MaxURLPathLength {
		h.notFound(w, r)
		return
	}
	if contentType, token, ok := page.PreviewAsked(r.URL); ok {
		if _, known := page.LookupPageType(contentType); known && h.servePreview(w, r, contentType, token) {
			return
		}
	}
	asked, ctx := r, context.WithoutCancel(r.Context())
	r = r.WithContext(ctx)
	stamp := h.Pages.SiteStamp(ctx) // before the site, or a page made with an old one would be kept under a new stamp
	site, err := h.site(r)
	if err != nil {
		h.failed(w, r, err)
		return
	}
	base, changes, err := h.Pages.Visited(ctx, site.RootPath.PathForURL(r.URL.Path))
	if err == nil && h.changes.Swap(changes) != changes { // by any program with the same database
		together.Changed(h.DB, "")
	}
	if errors.Is(err, page.ErrNotFound) && h.frontHasMoved(r, site) {
		h.servePage(w, asked)
		return
	}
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
	key, isPreview := "", page.IsPreview(ctx) // see visitFirst
	if h.Cache != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isPreview {
		key = h.pageKey(base, site, fmt.Sprint(stamp, ".", changes))
		if body, who, ok := h.cachedPage(asked, key); ok {
			writePage(w, http.StatusOK, body, who)
			return
		}
	}
	var own *turn
	if key != "" {
		id, name := base.ID*2, key
		if _, err := asked.Cookie(auth.SessionCookieName); err == nil {
			id, name = id+1, key+" signed in" // they may get another page
		}
		var other *turn
		if own, other = h.turns.take(id, name); other != nil {
			select {
			case <-other.over:
			case <-time.After(longestTurn):
			case <-asked.Context().Done():
				return
			}
			if body, who, ok := h.cachedPage(asked, key); ok {
				writePage(w, http.StatusOK, body, who)
				return
			}
		}
		defer own.end(false)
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
	visit, on := h.visit(asked, site), page.Showing(context.Background(), base.ID)
	if isPreview {
		on = page.InPreview(on, nil)
	}
	on = visit.In(on)
	streamfield.Bind(on, obj)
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
		if err := sameorigin.Check(asked, site.Origin); err != nil {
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
	h.writeAnswer(w, asked, key, own, obj, visit, on, answer)
}

// writeAnswer sends what a page answers: its template, or what an http.Handler does instead. It is kept under key,
// unless that is empty, and own is over before anything is sent: this visitor may be slow. The template gets the context on.
func (h *Handler) writeAnswer(w http.ResponseWriter, r *http.Request, key string, own *turn, p page.PageInterface, visit Visit, on context.Context, answer func() (any, error)) {
	before := together.LastFailure(h.DB)
	path := pathOf(p)
	var tmpl *pageSet
	if path != "" {
		var err error
		if tmpl, err = h.pageTemplate(path); err != nil {
			h.serverError(w, r, err)
			return
		}
	}
	data, err := answer()
	if err != nil {
		h.failed(w, r, fmt.Errorf("%s: %w", p.ContentType(), err))
		return
	}
	if handler, ok := data.(http.Handler); ok {
		own.end(false)
		handler.ServeHTTP(w, r)
		return
	}
	if tmpl == nil {
		h.serverError(w, r, fmt.Errorf("%s has no template, and it returned %T instead of an http.Handler", p.ContentType(), data))
		return
	}
	body, err := tmpl.render(inside.LeavePage(on, p.GetBasePage().ID), data) // a list of the newest stories may have this one, too
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	who := visit.Audience()
	if r.Method == http.MethodPost {
		who = OneVisitor
	}
	if key != "" && who <= SignedOut { // also when this visitor is gone by now
		if failure := together.LastFailure(h.DB); failure != before { // it may lack something
			h.Logger.Warn("gotail: site: a page is not kept for the next visitors, because a query has failed", "path", r.URL.Path, "error", *failure)
		} else {
			err := h.Cache.Set(context.WithoutCancel(r.Context()), who.key(key), slices.Concat([]byte(path+"\n"+tmpl.stamp+"\n"), body), pageCacheTTL)
			own.end(err == nil)
		}
	}
	own.end(false)
	writePage(w, http.StatusOK, body, who)
}

// pageCacheTTL is for what code changes in the database, which the key does not see.
const pageCacheTTL = time.Minute

// pageKey identifies a rendered page by its site, its last change, the templates of its parts and the site stamp.
func (h *Handler) pageKey(p *page.BasePage, site page.SiteTree, stamp string) string {
	return fmt.Sprintf("page:%d:%d:%d:%s:%s", site.ID, p.ID, p.UpdatedAt.UnixNano(), h.partsStamp(), stamp)
}

// cachedPage finds a page that was rendered with the template as it is now.
func (h *Handler) cachedPage(r *http.Request, key string) ([]byte, Audience, bool) {
	keptFor := []Audience{Everybody}
	if _, err := r.Cookie(auth.SessionCookieName); err != nil {
		keptFor = append(keptFor, SignedOut)
	}
	for _, who := range keptFor {
		kept, ok, err := h.Cache.Get(r.Context(), who.key(key))
		if !ok || err != nil {
			continue
		}
		path, kept, _ := bytes.Cut(kept, []byte("\n"))
		stamp, body, _ := bytes.Cut(kept, []byte("\n"))
		if tmpl, err := h.pageTemplate(string(path)); err == nil && tmpl.stamp == string(stamp) {
			return body, who, true
		}
	}
	return nil, Everybody, false
}

func writePage(w http.ResponseWriter, status int, body []byte, who Audience) {
	if who > SignedOut && w.Header().Get("Cache-Control") != "no-store" { // a route of the project may be stricter
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	if who != Everybody {
		w.Header().Add("Vary", "Cookie")
	}
	writeBody(w, status, "text/html; charset=utf-8", body)
}

func (h *Handler) serveRedirect(w http.ResponseWriter, r *http.Request, siteID uint) bool {
	if !h.Redirects || siteID == 0 {
		return false
	}
	res, ok := redirect.Resolve(h.DB.WithContext(r.Context()), siteID, r.URL.EscapedPath())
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

// frontHasMoved is for a path without a page. Another server, which shares no cache with this one, may have given the front
// page a new slug, and then no page is where this one looks. So it reads the sites again if the front page is not at its old
// path any more. It looks once a second at most.
func (h *Handler) frontHasMoved(r *http.Request, site page.SiteTree) bool {
	h.front.Lock()
	defer h.front.Unlock()
	if time.Since(h.front.lookedAt) > time.Second {
		h.front.lookedAt = time.Now()
		if _, err := h.Pages.GetPageByPath(r.Context(), site.RootPath); errors.Is(err, page.ErrNotFound) {
			h.Pages.ReloadSites(r.Context())
		}
	}
	now, err := h.site(r)
	return err == nil && now.RootPath != site.RootPath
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
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
