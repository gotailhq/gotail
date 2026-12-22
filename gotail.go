// Package gotail wires a GoTail application together. Register page types, snippets and
// settings on an App, call Setup, then Run.
package gotail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/cache"
	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/core/versioning"
	_ "github.com/gotailhq/gotail/internal/sqlitelower"
	"github.com/gotailhq/gotail/site"
)

// Config configures a GoTail application.
type Config struct {
	// DB is the database the app runs on. Unset is OpenSQLite("gotail.db").
	DB *gorm.DB
	// SiteName is the human-readable site name shown in the admin chrome.
	SiteName string
	// SecretKey is required: a long random string, such as the one `gotail init` writes.
	// It ties each session to its account's password, so changing it ends every session.
	SecretKey string
	// MediaDir is where uploaded files go when Storage is unset; defaults to "media".
	MediaDir string
	// Storage stores uploaded files and builds their public URLs. Unset uses MediaDir.
	Storage media.StorageBackend
	// Search indexes content and answers the admin's search. Unset uses
	// search.NewSimpleBackend.
	Search search.SearchBackend
	// Cache holds derived state and is shared by the app's instances. Unset uses memory
	// local to the process.
	Cache cache.Cache
	// AdminScripts and AdminStyles are URLs loaded on every admin page: a path this app
	// serves, or an absolute URL.
	AdminScripts []string
	AdminStyles  []string
	// MaxUploadSize is the largest upload in bytes. 0 means 32 MiB, negative means no
	// limit. Uploads are read into memory, so one request can use that much of it.
	MaxUploadSize int64
	// LoginRateLimitMax is how many failed sign-ins in a row an account is allowed before
	// it must wait. 0 means 5.
	LoginRateLimitMax int
	// DisableLoginRateLimit turns that wait off, for a deployment that stops password
	// guessing in front of the app.
	DisableLoginRateLimit bool
	// StaticDir is the directory served at /static/; defaults to "static".
	StaticDir string
	// BaseURL is the site's public base URL, such as "https://example.com".
	BaseURL string
	// AuditRetentionDays is how long the audit log is kept. 0 means
	// DefaultAuditRetentionDays, negative keeps every entry.
	AuditRetentionDays int
	// DisableAudit turns the audit log off. Stored entries are kept.
	DisableAudit bool
	// DisableRedirects turns redirects off. Stored redirects are kept.
	DisableRedirects bool
	// RevisionMaxPerObject is how many revisions a page or snippet keeps. 0 means
	// DefaultRevisionMaxPerObject, negative keeps every revision.
	RevisionMaxPerObject int
	// Debug prints a line for every request and keeps informational log messages.
	Debug bool
	// AuthUserModel is the project's own account model: a struct that embeds auth.User,
	// adds fields and names its own table. Changing it on a project that has accounts
	// needs a data migration.
	AuthUserModel auth.UserModel
	// ImageModel is the project's own image model: a struct that embeds media.Image, adds
	// fields and names its own table.
	ImageModel media.ImageModel
	// DocumentModel is the same for documents, embedding media.Document.
	DocumentModel media.DocumentModel
}

// DefaultAuditRetentionDays is used when Config.AuditRetentionDays is 0.
const DefaultAuditRetentionDays = 7

// DefaultRevisionMaxPerObject is used when Config.RevisionMaxPerObject is 0.
const DefaultRevisionMaxPerObject = 50

// App is a running GoTail application.
type App struct {
	cfg        Config
	db         *gorm.DB
	mux        *http.ServeMux
	sessions   *auth.Store
	enforcer   *rbac.Enforcer
	pages      *page.Store
	mediaStore *media.Store
	catalog    *i18n.MessageCatalog
	searchB    search.SearchBackend
	appCache   cache.Cache
	extras     *adminExtras
	// extRoutes are extension routes registered before Setup.
	extRoutes      []extRoute
	adminSrv       *admin.Server
	siteH          *site.Handler
	logger         *slog.Logger
	ownsDB         bool
	stopAudit      chan struct{} // closes to stop the audit retention job
	indexOnce      sync.Once
	indexer        *search.Indexer
	fallbacksWired atomic.Bool
	setupDone      atomic.Bool
	publicSite     atomic.Bool
}

// DefaultAdminCSP is the admin's content security policy. Inline styles are allowed
// because the admin sets them on elements. Inline script is not: the rich text editor
// renders stored HTML into the page.
const DefaultAdminCSP = "default-src 'self'; script-src 'self'; script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; " +
	"connect-src 'self' ws:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"

// SecretKeyMinLength is the key length below which New logs a warning.
const SecretKeyMinLength = 32

func checkSecretKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("gotail: Config.SecretKey is required and is empty; " +
			"generate one (openssl rand -base64 48) rather than inventing one")
	}
	return nil
}

// warnSecretKey only warns: refusing a short key would stop a project already using one.
func (a *App) warnSecretKey(key string) {
	if len(key) >= SecretKeyMinLength {
		return
	}
	a.logger.Warn("gotail: Config.SecretKey is shorter than it should be",
		"length", len(key), "minimum", SecretKeyMinLength,
		"hint", "openssl rand -base64 48")
}

// New opens the database, migrates the core tables and builds the app. Register page
// types, snippets and settings before calling Setup.
func New(cfg Config) (*App, error) {
	blocks.RegisterAll() // built-in StreamField block types
	if err := checkSecretKey(cfg.SecretKey); err != nil {
		return nil, err
	}
	if cfg.SiteName == "" {
		cfg.SiteName = "GoTail"
	}
	if cfg.MediaDir == "" {
		cfg.MediaDir = "media"
	}
	if cfg.StaticDir == "" {
		cfg.StaticDir = "static"
	}
	if cfg.MaxUploadSize == 0 {
		cfg.MaxUploadSize = media.DefaultMaxUploadSize
	}
	if cfg.LoginRateLimitMax == 0 {
		cfg.LoginRateLimitMax = admin.LoginRateLimitMax
	}
	// These models name their tables, so they are set before anything is migrated.
	if cfg.AuthUserModel != nil {
		auth.RegisterUserModel(cfg.AuthUserModel)
	} else {
		auth.ResetUserModel()
	}
	if cfg.ImageModel != nil {
		media.RegisterImageModel(cfg.ImageModel)
	}
	if cfg.DocumentModel != nil {
		media.RegisterDocumentModel(cfg.DocumentModel)
	}
	if cfg.ImageModel == nil && cfg.DocumentModel == nil {
		media.ResetModels()
	}

	db, err := cfg.database()
	if err != nil {
		return nil, fmt.Errorf("gotail: opening database: %w", err)
	}

	coreModels := []any{
		&page.BasePage{},
		&page.Site{},
		media.ImagePrototype(), // the built-in images table, or the project's model
		&media.Rendition{},
		media.DocumentPrototype(),
		auth.UserPrototype(), // the built-in users table, or the project's model
		&versioning.Revision{},
		&search.ContentIndex{},
	}
	for _, m := range coreModels {
		if err := db.AutoMigrate(m); err != nil {
			return nil, fmt.Errorf("gotail: migrating %T: %w", m, err)
		}
	}
	if err := audit.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	if err := redirect.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	if err := auth.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}

	// A session is tied to its account's password, so changing it ends other sessions.
	sessions := auth.NewStore(db, 0)
	sessions.Configure(auth.NewUserStore(db), cfg.SecretKey)
	enforcer := rbac.NewEnforcer()
	appCache := cfg.Cache
	if appCache == nil {
		appCache = cache.NewMemory()
	}
	pages := page.NewStore(db).UseCache(appCache)
	pages.SetBaseURL(cfg.BaseURL)
	// These defaults are process-wide.
	page.UseDefaultDB(db)
	page.UseDefaultCache(appCache)
	rbac.UseDefaultCache(appCache)
	page.SetDefaultBaseURL(cfg.BaseURL)
	storage := cfg.MediaStorage()
	media.UseDefaultStorage(storage)
	mediaStore := media.NewStore(db, storage)
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{i18n.DefaultLocale: {}})

	searchBackend := cfg.Search
	if searchBackend == nil {
		searchBackend = search.NewSimpleBackend(db)
	}

	extras := newAdminExtras(cfg.Debug)
	extras.addURLs(cfg.AdminScripts, cfg.AdminStyles)

	app := &App{
		cfg:        cfg,
		ownsDB:     cfg.DB == nil,
		db:         db,
		mux:        http.NewServeMux(),
		sessions:   sessions,
		enforcer:   enforcer,
		pages:      pages,
		mediaStore: mediaStore,
		catalog:    catalog,
		searchB:    searchBackend,
		appCache:   appCache,
		extras:     extras,
		logger:     defaultLogger(cfg.Debug),
	}
	app.warnSecretKey(cfg.SecretKey)
	return app, nil
}

// MediaStorage returns Storage, or the disk backend under MediaDir when it is unset.
func (c Config) MediaStorage() media.StorageBackend {
	if c.Storage != nil {
		return c.Storage
	}
	dir := c.MediaDir
	if dir == "" {
		dir = "media"
	}
	return media.NewLocalBackend(dir)
}

const defaultDatabasePath = "gotail.db"

func (c Config) database() (*gorm.DB, error) {
	if c.DB != nil {
		return c.DB, nil
	}
	return OpenSQLite(defaultDatabasePath)
}

// OpenSQLite opens a SQLite file for a site: visitors read while an editor saves, and
// saves at the same moment wait for each other instead of failing.
func OpenSQLite(path string) (*gorm.DB, error) {
	if path == ":memory:" {
		return nil, errors.New("gotail: OpenSQLite needs a file, because every connection to :memory: gets a database of its own")
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	dsn := path + sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	return gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

// SetLogger replaces the app's logger. Call it before Setup.
func (a *App) SetLogger(l *slog.Logger) {
	if l != nil {
		a.logger = l
		if a.adminSrv != nil {
			a.adminSrv.SetLogger(l)
		}
	}
}

// defaultLogger is the standard logger, limited to warnings and errors without debug.
func defaultLogger(debug bool) *slog.Logger {
	l := slog.Default()
	if debug {
		return l
	}
	return slog.New(quiet{Handler: l.Handler()})
}

// quiet drops records below warnings.
type quiet struct {
	slog.Handler
}

func (h quiet) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn && h.Handler.Enabled(ctx, level)
}

func (h quiet) WithAttrs(attrs []slog.Attr) slog.Handler {
	return quiet{Handler: h.Handler.WithAttrs(attrs)}
}

func (h quiet) WithGroup(name string) slog.Handler {
	return quiet{Handler: h.Handler.WithGroup(name)}
}

// StartAuditRetention deletes audit entries older than the retention window, at once and
// then daily until Close. Run calls it; an app that serves Handler itself must do so too.
func (a *App) StartAuditRetention() {
	days := a.cfg.AuditRetentionDays
	if days < 0 || a.db == nil || a.cfg.DisableAudit {
		return // keeping everything, or nothing to keep
	}
	if days == 0 {
		days = DefaultAuditRetentionDays
	}
	store := audit.NewStore(a.db)
	purge := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cutoff := time.Now().UTC().AddDate(0, 0, -days)
		n, err := store.PurgeBefore(ctx, cutoff)
		if err != nil {
			a.logger.Error("gotail: purging audit log", "error", err)
			return
		}
		if n > 0 {
			a.logger.Info("gotail: purged audit log", "entries", n, "older_than_days", days)
		}
	}

	// Not in the goroutine: callers may rely on the first pass being done.
	purge()

	a.stopAudit = make(chan struct{})
	stop := a.stopAudit
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				purge()
			}
		}
	}()
}

func (a *App) revisionMaxPerObject() int {
	if a.cfg.RevisionMaxPerObject == 0 {
		return DefaultRevisionMaxPerObject
	}
	return a.cfg.RevisionMaxPerObject
}

// PruneRevisions trims each page's and snippet's history to Config.RevisionMaxPerObject,
// keeping the newest. Run calls it at startup.
func (a *App) PruneRevisions() {
	maxPerObject := a.revisionMaxPerObject()
	if a.db == nil || maxPerObject <= 0 {
		return // told to keep everything
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := versioning.NewStore(a.db).PruneToMaxPerObject(ctx, maxPerObject)
	if err != nil {
		a.logger.Error("gotail: trimming revisions", "error", err)
		return
	}
	if n > 0 {
		a.logger.Info("gotail: trimmed revisions", "revisions", n, "kept_per_object", maxPerObject)
	}
}

func (a *App) pruneSessions() {
	if a.db == nil {
		return
	}
	n, err := a.sessions.PruneExpired()
	if err != nil {
		a.logger.Error("gotail: pruning sessions", "error", err)
		return
	}
	if n > 0 {
		a.logger.Info("gotail: pruned expired sessions", "sessions", n)
	}
}

// DB returns the app's database.
func (a *App) DB() *gorm.DB { return a.db }

// Mux returns the app's router, for the project's own routes:
//
//	app.Mux().HandleFunc("GET /api/articles/{id}", getArticle)
func (a *App) Mux() *http.ServeMux { return a.mux }

// Handler returns the whole app as an http.Handler, for serving it from your own server.
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(a.withStore(a.mux)) }

// withStore puts the media store in the request context, where renditions need it.
func (a *App) withStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(media.WithStore(r.Context(), a.mediaStore)))
	})
}

// withSecurityHeaders adds the security headers to every response. It sets no content
// security policy, because only the project knows what its templates load.
func (a *App) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// A guessed type could turn an uploaded file into a script on this origin.
		h.Set("X-Content-Type-Options", "nosniff")
		// Framing the admin would allow clickjacking.
		h.Set("X-Frame-Options", "DENY")
		// Other sites see the origin, never the path or the query.
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// Only for an HTTPS site: browsers then refuse plain HTTP for a year.
		if strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// Config returns the configuration the App was built with.
func (a *App) Config() Config { return a.cfg }

// RegisterPageType registers a page type. Call it before Setup.
func (a *App) RegisterPageType(p page.PageInterface) { page.RegisterPageType(p) }

// RegisterSnippet registers a snippet type. Call it before Setup.
func (a *App) RegisterSnippet(s snippet.SnippetInterface) {
	snippet.RegisterSnippet(s)
}

// RegisterSetting registers a setting type. Call it before Setup.
func (a *App) RegisterSetting(s setting.SettingInterface) {
	setting.RegisterSetting(s)
}

// ErrSuperuserExists is returned by CreateSuperuser when a superuser already exists.
var ErrSuperuserExists = errors.New("gotail: superuser already exists")

// CreateSuperuser creates the first superuser from code and closes the setup page.
func (a *App) CreateSuperuser(email, password, firstName, lastName string) (*auth.User, error) {
	n, err := auth.CountSuperusers(context.Background(), a.db)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrSuperuserExists
	}
	u, err := auth.CreateSuperuser(a.db, email, password, firstName, lastName)
	if err != nil {
		return nil, err
	}
	if a.adminSrv != nil {
		a.adminSrv.SetSetupToken("")
	}
	return u, nil
}

// Setup migrates the tables of the registered types, prepares the page tree and the
// default site, and mounts the admin. The public site is mounted only when a registered
// page type has a template. Register every type first; a second call does nothing.
func (a *App) Setup() {
	if !a.setupDone.CompareAndSwap(false, true) {
		return
	}

	for _, reg := range snippet.AllSnippets() {
		if err := a.db.AutoMigrate(reg.Proto); err != nil {
			panic(fmt.Sprintf("gotail: migrating %T: %v", reg.Proto, err))
		}
	}
	for _, reg := range setting.AllSettings() {
		if err := a.db.AutoMigrate(reg.Proto); err != nil {
			panic(fmt.Sprintf("gotail: migrating %T: %v", reg.Proto, err))
		}
	}
	if err := page.MigrateExtras(a.db); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}

	if err := a.ensureRootAndSite(); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}

	a.watchContentForSearch()
	a.rebuildSearchIndex()

	a.mountAdmin()
	a.mountPublicSite()
	a.setupNoRoute() // the SPA under /admin/
}

// mountAdmin builds the admin server and mounts its JSON API.
func (a *App) mountAdmin() {
	srv := admin.NewServer(a.db, a.sessions, a.enforcer, a.pages, a.mediaStore, a.catalog, a.cfg.SiteName,
		a.searchIndexer(), a.redirects())
	srv.SetLogger(a.logger)
	srv.SetAuditEnabled(!a.cfg.DisableAudit)
	srv.SetRedirectsEnabled(!a.cfg.DisableRedirects)
	// Over plain HTTP a browser would not send a Secure cookie back.
	srv.SetSecureCookies(strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://"))
	// The admin needs the limit too, to refuse a large upload before buffering it.
	a.mediaStore.SetMaxUploadSize(a.cfg.MaxUploadSize)
	a.mediaStore.SetLogger(a.logger)
	srv.SetMaxUploadSize(a.cfg.MaxUploadSize)
	if a.cfg.DisableLoginRateLimit {
		srv.SetLoginRateLimitEnabled(false)
	} else {
		srv.SetLoginRateLimit(a.cfg.LoginRateLimitMax)
	}
	srv.SetRevisionMaxPerObject(a.revisionMaxPerObject())
	srv.Mount(a.mux)
	for _, r := range a.extRoutes {
		srv.HandleExtension(r.name, r.perm, r.handler)
	}
	a.extRoutes = nil
	a.adminSrv = srv
}

func (a *App) redirects() *redirect.Store {
	if a.cfg.DisableRedirects {
		return nil
	}
	return redirect.NewStore(a.db)
}

// Redirects returns the redirect store, or nil when Config.DisableRedirects is set.
func (a *App) Redirects() *redirect.Store { return a.redirects() }

// Search returns the search backend that the admin uses.
func (a *App) Search() search.SearchBackend { return a.searchB }

// SearchIndexer returns the writer of the search index. Pages are indexed when they are
// saved; index any other content that your own code saves.
func (a *App) SearchIndexer() *search.Indexer { return a.searchIndexer() }

func (a *App) searchIndexer() *search.Indexer {
	a.indexOnce.Do(func() {
		a.indexer = search.NewIndexer(a.pages, a.searchB)
	})
	return a.indexer
}

// watchContentForSearch indexes pages through the page hooks, so a page saved by any code
// is indexed. The admin's handlers index the other content types themselves.
func (a *App) watchContentForSearch() {
	index := func(ctx context.Context, p *page.BasePage) error {
		if err := a.searchIndexer().IndexPage(ctx, p); err != nil {
			a.logger.Error("gotail: indexing a page for search", "error", err)
		}
		return nil
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	// The index also records whether a page is live.
	hooks.AfterUnpublish(index)
	hooks.AfterMove(func(ctx context.Context, p *page.BasePage, _, _ string) error {
		if err := a.searchIndexer().IndexPagesBelow(ctx, p); err != nil {
			a.logger.Error("gotail: indexing the pages below a moved page", "error", err)
		}
		return index(ctx, p)
	})
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		if p.ContentType == "" || p.ID == 0 {
			return nil
		}
		if err := a.searchIndexer().Remove(ctx, p.ContentType, p.ID); err != nil {
			a.logger.Error("gotail: dropping a page from the search index", "error", err)
		}
		return nil
	})
}

// rebuildSearchIndex indexes all content when the built-in index table is empty.
func (a *App) rebuildSearchIndex() {
	var n int64
	if err := a.db.Model(&search.ContentIndex{}).Count(&n).Error; err != nil {
		a.logger.Error("gotail: reading the search index", "error", err)
		return
	}
	if n > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := a.searchIndexer().Rebuild(ctx); err != nil {
		a.logger.Error("gotail: building the search index", "error", err)
	}
}

// mountPublicSite always mounts media and static files. It mounts pages, the sitemap and
// robots.txt only when a registered page type has a template.
func (a *App) mountPublicSite() {
	h := site.New(a.db, a.pages, a.mediaStore, a.cfg.StaticDir, a.cfg.BaseURL).UseCache(a.appCache).
		UseFavicon(adminFavicon()).
		WithRedirects(a.redirects()).
		WithLogger(a.logger)
	if page.AnyPublicTemplate() {
		h.Register(a.mux)
		a.publicSite.Store(true)

		// Process-wide: {{.Body.Content}} in a template cannot carry a request context.
		streamfield.SetDefaultResolvers(streamfield.DefaultResolvers{
			Media:        a.resolveMedia,
			Document:     a.resolveDocument,
			Snippet:      a.renderSnippet,
			Page:         a.resolvePageURL,
			PageInfo:     a.resolvePageInfo,
			DocumentType: a.resolveDocumentType,
			ImageType:    a.resolveImageType,
		})
	} else {
		h.RegisterAssets(a.mux)
	}
	a.siteH = h
}

// HasPublicSite reports whether Setup mounted the public site, which it does when a
// registered page type has a template.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

// APIOnly is the opposite of HasPublicSite.
func (a *App) APIOnly() bool { return !a.publicSite.Load() }

// resolveMedia returns an image's public URL and alt text.
func (a *App) resolveMedia(ctx context.Context, id uint) (string, string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", "", err
	}
	return img.URL(), img.AltText, nil
}

// resolveDocument returns a document's public URL and title.
func (a *App) resolveDocument(ctx context.Context, id uint) (string, string, error) {
	doc, err := a.mediaStore.GetDocument(ctx, id)
	if err != nil {
		return "", "", err
	}
	return doc.URL(), doc.Title, nil
}

// renderSnippet loads a snippet row and renders it as simple inline HTML.
func (a *App) renderSnippet(ctx context.Context, typ string, id uint) (template.HTML, error) {
	reg, ok := snippet.LookupSnippet(typ)
	if !ok {
		return "", fmt.Errorf("unknown snippet type %q", typ)
	}
	inst := reg.New()
	if err := a.db.WithContext(ctx).First(inst, id).Error; err != nil {
		return "", fmt.Errorf("loading snippet: %w", err)
	}
	return snippet.RenderHTML(inst), nil
}

// resolvePageInfo reports a page's content type and whether it is published.
func (a *App) resolvePageInfo(ctx context.Context, id uint) (string, bool, error) {
	base, err := a.pages.GetPage(ctx, id)
	if err != nil {
		return "", false, err
	}
	return base.ContentType, base.Live, nil
}

// resolveDocumentType returns a document's MIME type.
func (a *App) resolveDocumentType(ctx context.Context, id uint) (string, error) {
	doc, err := a.mediaStore.GetDocument(ctx, id)
	if err != nil {
		return "", err
	}
	return doc.MimeType, nil
}

// resolveImageType reports an image's MIME type.
func (a *App) resolveImageType(ctx context.Context, id uint) (string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", err
	}
	return img.MimeType, nil
}

// ReloadSite makes every part of the app read the sites again, for code that changes the
// sites table with SQL.
func (a *App) ReloadSite() { a.pages.ReloadSites(context.Background()) }

// SiteRoot returns the default site and the page that serves "/" for it. A project with
// several sites uses page.Store.SiteForHost instead.
func (a *App) SiteRoot(ctx context.Context) (*page.Site, *page.BasePage, error) {
	site, err := a.pages.FindDefaultSite(ctx)
	if err != nil {
		return nil, nil, err
	}
	root, err := a.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		return nil, nil, err
	}
	return site, root, nil
}

// resolvePageURL returns a live page's URL.
func (a *App) resolvePageURL(ctx context.Context, id uint) (string, error) {
	base, err := a.pages.GetPage(ctx, id)
	if err != nil || !base.Live {
		return "", fmt.Errorf("page %d is not live", id)
	}
	return base.GetURL(), nil
}

// ensureRootAndSite gives an empty page tree its abstract root, a published homepage and
// a default site. API-only projects need them too: page URLs are measured from the site.
func (a *App) ensureRootAndSite() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	registerRootPageType()
	if err := a.pages.MigrateToAbstractRoot(ctx); err != nil && !errors.Is(err, page.ErrNotFound) {
		return err
	}
	root, err := a.pages.EnsureAbstractRoot(ctx)
	if err != nil {
		return err
	}

	var homeID uint
	var count int64
	if err := a.db.WithContext(ctx).Model(&page.BasePage{}).Where("depth = 1").Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		homeType := bootstrapPageType()
		if homeType == "" {
			// No page type is registered, so there is no homepage to create.
			return nil
		}
		p, err := page.NewPageInstance(homeType)
		if err != nil {
			return err
		}
		base := p.GetBasePage()
		base.Title = "Home"
		base.Slug = "home"
		if err := a.pages.CreatePage(ctx, root, p); err != nil {
			return err
		}
		if err := a.pages.Publish(ctx, p); err != nil {
			return err
		}
		homeID = base.ID
	} else {
		var home page.BasePage
		if err := a.db.WithContext(ctx).Where("depth = 1").First(&home).Error; err != nil {
			return err
		}
		homeID = home.ID
	}
	if homeID == 0 {
		return nil
	}
	return a.pages.EnsureDefaultSite(ctx, hostFromBaseURL(a.cfg.BaseURL), homeID)
}

// registerRootPageType registers the abstract root once per process: a process may build
// several apps, and registering a type twice panics.
func registerRootPageType() {
	if _, ok := page.LookupPageType(page.RootPageContentType); ok {
		return
	}
	page.RegisterPageType(&page.RootPage{})
}

// bootstrapPageType picks the type of the first homepage: the first registered type with
// a template, or else the first registered type.
func bootstrapPageType() string {
	first := ""
	for _, t := range page.PageTypesInRegistrationOrder() {
		if t == page.RootPageContentType {
			continue
		}
		if first == "" {
			first = t
		}
		if page.HasTemplate(t) {
			return t
		}
	}
	return first
}

// hostFromBaseURL returns the hostname of a base URL, or "localhost" without one.
func hostFromBaseURL(baseURL string) string {
	if baseURL == "" {
		return "localhost"
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return "localhost"
	}
	return u.Hostname()
}

// setupNoRoute serves the admin SPA for every /admin path that no API route claims.
func (a *App) setupNoRoute() {
	if !a.fallbacksWired.CompareAndSwap(false, true) {
		return
	}
	spa := func(w http.ResponseWriter, r *http.Request) { serveSPA(w, r, a.cfg.SiteName, a.extras) }
	a.mux.HandleFunc("/admin/", spa)
	a.mux.HandleFunc("/admin", spa)
}

// printStartup prints the site and admin URLs and how to stop the server.
func (a *App) printStartup(w io.Writer, addr string) {
	base := a.publicBase(addr)
	fmt.Fprintf(w, "%s is running at %s/ — the admin is at %s/admin/\n", a.cfg.SiteName, base, base)
	fmt.Fprintln(w, "Press Ctrl+C to stop.")
}

// publicBase is Config.BaseURL, or the address the server listens on.
func (a *App) publicBase(addr string) string {
	if base := strings.TrimRight(a.cfg.BaseURL, "/"); base != "" {
		return base
	}
	host, port := "localhost", addr
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		if h := addr[:i]; h != "" {
			host = h // ":8081" and "8081" both mean localhost
		}
		port = addr[i+1:]
	}
	return "http://" + host + ":" + port
}

// logRequests prints one line per request to w, without the query string.
func logRequests(h http.Handler, w io.Writer) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: rw}
		h.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK // nothing was written: the default is 200
		}
		fmt.Fprintf(w, "[%s] %q %d %s\n", start.Format("15:04:05"), r.Method+" "+r.URL.Path, status,
			time.Since(start).Round(time.Millisecond))
	})
}

// statusRecorder records the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Run serves the app on addr until SIGINT or SIGTERM. Call Setup first.
func (a *App) Run(addr string) error {
	if !a.setupDone.Load() {
		panic("gotail: Run needs a prepared app; call app.Setup() before app.Run()")
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	a.StartAuditRetention()
	a.PruneRevisions()
	a.pruneSessions()
	link := a.setupLink(addr)
	a.printStartup(os.Stdout, addr)
	if link != "" {
		fmt.Println("No account exists yet: create the first admin at " + link)
	}
	handler := a.Handler()
	if a.cfg.Debug {
		handler = logRequests(handler, os.Stdout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the program at once
	defer stop()
	return serve(ctx, l, handler)
}

const shutdownTimeout = 10 * time.Second

func serve(ctx context.Context, l net.Listener, handler http.Handler) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	fmt.Println("Stopping the server…")
	wait, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if errors.Is(srv.Shutdown(wait), context.DeadlineExceeded) {
		fmt.Printf("Some requests were still running after %s and were cut off.\n", shutdownTimeout)
		return srv.Close()
	}
	return nil
}

// setupLink returns the link for creating the first admin, or "" when a superuser
// exists. The token is only printed to stdout, so that no visitor can use the endpoint.
func (a *App) setupLink(addr string) string {
	if a.adminSrv == nil {
		return ""
	}
	n, err := auth.CountSuperusers(context.Background(), a.db)
	if err != nil || n > 0 {
		return ""
	}
	token := setupToken()
	a.adminSrv.SetSetupToken(token)

	return a.publicBase(addr) + "/admin/setup?token=" + token
}

// setupToken returns the token for creating the first admin. Whoever has it becomes a
// superuser, so it is as long as a session token.
func setupToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// Close stops background jobs and closes the database, unless the project passed it in.
func (a *App) Close() error {
	if a.stopAudit != nil {
		close(a.stopAudit)
		a.stopAudit = nil
	}
	if !a.ownsDB {
		return nil
	}
	sqlDB, err := a.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
