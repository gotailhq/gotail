// Package gotail is a CMS framework: a project describes its content as Go structs, and gets
// an admin with drafts, reviews and a media library, and a public site from its templates.
//
// Register page types, snippets and settings on an App, call Setup, then Run.
package gotail

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/admin"
	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/redirect"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
	"gotail.org/internal/together"
	"gotail.org/site"
)

// Config configures a GoTail application.
type Config struct {
	// DB is the database the app runs on. Unset is SQLite at gotail.db.
	DB *gorm.DB
	// SiteName is the human-readable site name shown in the admin chrome.
	SiteName string
	// AdminName and AdminLogo take the place of GoTail's name and picture in the admin. The
	// logo is a URL like "/static/logo.svg", seen on dark and on light backgrounds.
	AdminName string
	AdminLogo string
	// SecretKey is required: a long random string, such as `gotail secret` prints.
	// It ties each session to its account's password, so changing it ends every session.
	SecretKey string
	// MediaDir is where uploaded files go when Storage is unset; defaults to "media".
	MediaDir string
	// Storage stores uploaded files and builds their public URLs. Unset uses MediaDir.
	Storage media.StorageBackend
	// Search answers the admin's search. Unset uses search.NewSimpleBackend.
	Search search.SearchBackend
	// Cache is shared by the app's instances. Unset uses the memory of this process.
	Cache cache.Cache
	// RichText is the editor for rich text. Unset uses richtext.TiptapBackend.
	RichText richtext.Backend
	// AdminScripts and AdminStyles are URLs that every admin page loads.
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
	// Embed holds the project's templates and its StaticDir, packed into the program with
	// go:embed. A file on the disk goes first, so that an edit shows at once.
	Embed fs.FS
	// TemplateFuncs are functions for every template: {{upper .Title}}.
	TemplateFuncs template.FuncMap
	// Custom is for things of your own, such as a mail client. A Request has them.
	Custom any
	// BaseURL is the site's public base URL, such as "https://example.com".
	BaseURL string
	// PreviewURL is where your own front end shows a page while it is edited: a path of the
	// site, such as "/preview", or a whole address if the front end has one of its own. It is
	// for page types without a template: GoTail shows the others itself. See Request.Preview.
	PreviewURL string
	// AuditRetentionDays is how long the audit log is kept. 0 means
	// DefaultAuditRetentionDays, negative keeps every entry.
	AuditRetentionDays int
	// DisableAudit turns the audit log off. Stored entries are kept.
	DisableAudit bool
	// DisableRedirects turns redirects off. Stored redirects are kept.
	DisableRedirects bool
	// RevisionMaxPerObject is how many revisions a page or snippet keeps, besides the one that
	// is online. 0 means DefaultRevisionMaxPerObject, negative keeps every revision.
	RevisionMaxPerObject int
	// Debug prints a line for every request and keeps informational log messages.
	Debug bool
	// AuthUserModel is the project's own account model: a struct that embeds auth.User and
	// adds fields. The accounts that are there stay, and get them too.
	AuthUserModel auth.UserModel
	// ImageModel is the project's own image model: a struct that embeds media.Image and
	// adds fields.
	ImageModel media.ImageModel
	// DocumentModel is the same for documents, embedding media.Document.
	DocumentModel media.DocumentModel
}

// DefaultAuditRetentionDays is used when Config.AuditRetentionDays is 0.
const DefaultAuditRetentionDays = 7

// DefaultRevisionMaxPerObject is used when Config.RevisionMaxPerObject is 0.
const DefaultRevisionMaxPerObject = 50

var running atomic.Pointer[App]

// GetApp is the running app, for code that has no Request.
func GetApp() *App {
	if app := running.Load(); app != nil {
		return app
	}
	panic("gotail: GetApp needs gotail.New first")
}

// App is a running GoTail application.
type App struct {
	cfg        Config
	db         *gorm.DB
	mux        *http.ServeMux
	sessions   *auth.Store
	enforcer   *rbac.Enforcer
	pages      *page.Store
	mediaStore *media.Store
	searchB    search.SearchBackend
	appCache   cache.Cache
	extras     *adminExtras
	// extRoutes are extension routes registered before Setup.
	extRoutes      []extRoute
	adminSrv       *admin.Server
	siteH          *site.Handler
	logger         *slog.Logger
	previewAt      *url.URL // Config.PreviewURL, or nil
	ownsDB         bool
	stopAudit      chan struct{} // closes to stop the audit retention job
	indexOnce      sync.Once
	indexer        *search.Indexer
	fallbacksWired atomic.Bool
	setupDone      atomic.Bool
	closed         atomic.Bool
	publicSite     atomic.Bool
}

// DefaultAdminCSP is the admin's content security policy. Inline styles are allowed
// because the admin sets them on elements. Inline script is not: the rich text editor
// renders stored HTML into the page.
const DefaultAdminCSP = "default-src 'self'; script-src 'self'; script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; " +
	"connect-src 'self' ws:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"

// previewAt reads PreviewURL: a whole address, or a path of the site. nil means none.
func (c Config) previewAt() (*url.URL, error) {
	if c.PreviewURL == "" {
		return nil, nil
	}
	at, err := url.Parse(c.PreviewURL)
	whole := err == nil && at.Host != "" && (at.Scheme == "http" || at.Scheme == "https")
	if !whole && (err != nil || at.Scheme != "" || at.Host != "" || !strings.HasPrefix(at.Path, "/")) {
		return nil, fmt.Errorf("gotail: Config.PreviewURL is %q; it has to be an address such as "+
			"https://example.com/preview, or a path such as /preview", c.PreviewURL)
	}
	return at, nil
}

// SecretKeyMinLength is the key length below which New logs a warning.
const SecretKeyMinLength = 32

const secretKeyHint = "do not invent one, `gotail secret` or `openssl rand -base64 48` prints it"

func checkSecretKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("gotail: Config.SecretKey is required and is empty; " + secretKeyHint)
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
		"hint", secretKeyHint)
}

// New opens the database, migrates the core tables and builds the app. Register page
// types, snippets and settings before calling Setup.
func New(cfg Config) (*App, error) {
	blocks.RegisterAll() // built-in StreamField block types
	if err := checkSecretKey(cfg.SecretKey); err != nil {
		return nil, err
	}
	previewAt, err := cfg.previewAt()
	if err != nil {
		return nil, err
	}
	if cfg.SiteName == "" {
		cfg.SiteName = cmp.Or(cfg.AdminName, "GoTail")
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

	ownsDB := cfg.DB == nil
	if cfg.DB, err = cfg.database(); err != nil {
		return nil, fmt.Errorf("gotail: opening database: %w", err)
	}
	if err := errors.Join(page.ReadTypes(cfg.DB), together.Use(cfg.DB, tableOfRef)); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	// PostgreSQL refuses a prepared SELECT * once a newer server has added a column.
	db := cfg.DB.Session(&gorm.Session{QueryFields: true})

	if err := migrate.OneAtATime(db, func() error { return migrateCore(db) }); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}

	sessions := auth.NewStore(db, cfg.SecretKey, 0)
	enforcer := rbac.NewEnforcer()
	appCache := cfg.Cache
	if appCache == nil {
		appCache = cache.NewMemory()
	}
	pages := page.NewStore(db).UseCache(appCache)
	pages.SetBaseURL(cfg.BaseURL)
	// These defaults are process-wide.
	page.UseDefaultDB(db)
	snippet.UseDefaultDB(db)
	page.UseDefaultCache(appCache)
	rbac.UseDefaultCache(appCache)
	auth.UseDefaultStore(sessions)
	page.SetDefaultBaseURL(cfg.BaseURL)
	richtext.UseDefaultBackend(cfg.RichText)
	storage := cfg.MediaStorage()
	mediaStore := media.NewStore(db, storage)
	media.UseDefaultStore(mediaStore)

	searchBackend := cfg.Search
	if searchBackend == nil {
		searchBackend = search.NewSimpleBackend(db)
	}

	extras := newAdminExtras(cfg.Debug)
	if cfg.RichText != nil {
		extras.registerEditor(cfg.RichText.Editor())
	}
	extras.addURLs(cfg.AdminScripts, cfg.AdminStyles)
	extras.images = []string{mediaStore.FileURL("image"), cfg.AdminLogo}

	app := &App{
		cfg:        cfg,
		ownsDB:     ownsDB,
		db:         db,
		mux:        http.NewServeMux(),
		sessions:   sessions,
		enforcer:   enforcer,
		pages:      pages,
		mediaStore: mediaStore,
		searchB:    searchBackend,
		appCache:   appCache,
		extras:     extras,
		previewAt:  previewAt,
		logger:     defaultLogger(cfg.Debug),
	}
	extras.frames = app.previewOrigins
	app.warnSecretKey(cfg.SecretKey)
	running.Store(app)
	return app, nil
}

func migrateCore(db *gorm.DB) error {
	for _, m := range []any{
		media.ImagePrototype(), // the built-in images table, or the project's model
		&media.Rendition{},
		media.DocumentPrototype(),
		auth.UserPrototype(), // the built-in users table, or the project's model
		&versioning.Revision{},
		&search.ContentIndex{},
	} {
		if err := migrate.Tables(db, m); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	for _, tables := range []func(*gorm.DB) error{page.Migrate, audit.Migrate, redirect.Migrate, auth.Migrate} {
		if err := tables(db); err != nil {
			return err
		}
	}
	return nil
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

func (c Config) database() (*gorm.DB, error) {
	if c.DB != nil {
		return c.DB, nil
	}
	return gorm.Open(sqlite.Open("gotail.db"), &gorm.Config{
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

func (a *App) DB() *gorm.DB { return a.db }

// Pages creates, changes and publishes pages from your own code, as the admin does.
func (a *App) Pages() *page.Store { return a.pages }

// Media is the library of images and documents.
func (a *App) Media() *media.Store { return a.mediaStore }

// Mux returns the app's router, for the project's own routes:
//
//	app.Mux().HandleFunc("GET /api/articles/{id}", getArticle)
func (a *App) Mux() *http.ServeMux { return a.mux }

// Handler returns the whole app as an http.Handler, for serving it from your own server.
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(a.mux) }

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
		markPreviews(next).ServeHTTP(w, r)
	})
}

// markPreviews is also for the routes of the project: one may show a preview, or answer a
// front end that does.
func markPreviews(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := page.PreviewAsked(r.URL); ok {
			site.PreviewHeaders(w.Header())
		}
		next.ServeHTTP(w, r)
	})
}

// previewOf is Config.PreviewURL for a page. A path is one of the site that the page is on.
// Only a route in Mux is wherever the admin is.
func (a *App) previewOf(p *page.BasePage) *url.URL {
	if a.previewAt.Host != "" || a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return a.previewAt
	}
	origin := cmp.Or(p.Site().Origin, strings.TrimRight(a.cfg.BaseURL, "/"))
	at, err := url.Parse(origin + a.previewAt.String())
	if err != nil {
		return a.previewAt
	}
	return at
}

func (a *App) hasPreviewRoute() bool {
	_, route := a.mux.Handler(&http.Request{Method: http.MethodGet, URL: a.previewAt})
	return route != "" && (route != "/" || !a.publicSite.Load())
}

// previewOrigins are the addresses besides the admin's own that it shows previews from.
func (a *App) previewOrigins() []string {
	if a.previewAt == nil {
		return nil
	}
	if a.previewAt.Host != "" {
		return []string{a.cfg.PreviewURL}
	}
	if a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return nil
	}
	origins, err := a.pages.Origins(context.Background())
	if err != nil {
		a.logger.Error("gotail: reading the sites for previews", "error", err)
	}
	return append(origins, a.cfg.BaseURL)
}

// Config is the configuration, with the defaults filled in and without the SecretKey.
func (a *App) Config() Config {
	cfg := a.cfg
	cfg.SecretKey = ""
	return cfg
}

// RegisterPageType registers a page type. All types have to be registered before Setup.
func (a *App) RegisterPageType(p page.PageInterface) {
	formfield.CheckMethods(p, reflect.TypeFor[withContext]())
	formfield.CheckMethods(p, reflect.TypeFor[withPost]())
	a.beforeSetup("RegisterPageType", p)
	page.RegisterPageType(p)
}

func (a *App) RegisterSnippet(s snippet.SnippetInterface) {
	a.beforeSetup("RegisterSnippet", s)
	snippet.RegisterSnippet(s)
}

func (a *App) RegisterSetting(s setting.SettingInterface) {
	a.beforeSetup("RegisterSetting", s)
	setting.RegisterSetting(s)
}

func (a *App) beforeSetup(name string, v any) {
	if a.setupDone.Load() {
		panic(fmt.Sprintf("gotail: app.%s(%T) has to come before app.Setup(), which makes the tables", name, v))
	}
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

	if err := migrate.OneAtATime(a.db, a.setup); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}
}

func (a *App) setup() error {
	if err := checkTables(); err != nil {
		return err
	}
	var models []any
	for _, reg := range snippet.AllSnippets() {
		models = append(models, reg.Proto)
	}
	for _, reg := range setting.AllSettings() {
		models = append(models, reg.Proto)
	}
	for _, m := range models {
		if err := migrate.Tables(a.db, m); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	if err := page.MigrateExtras(a.db); err != nil {
		return err
	}
	if err := a.ensureRootAndSite(); err != nil {
		return err
	}

	a.watchContentForSearch()
	a.rebuildSearchIndex()

	a.mountAdmin()
	a.mountPublicSite()
	a.setupNoRoute() // the SPA under /admin/
	return nil
}

// mountAdmin builds the admin server and mounts its JSON API.
func (a *App) mountAdmin() {
	srv := admin.NewServer(a.db, a.sessions, a.enforcer, a.pages, a.mediaStore, a.cfg.SiteName,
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
	if a.previewAt != nil {
		srv.SetPreviewURL(a.previewOf)
	}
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

// Search finds content, for a search page of your own. Everything saved in the admin and
// every page is indexed already; index what else your own code saves with its Index.
func (a *App) Search() *search.Indexer { return a.searchIndexer() }

func (a *App) searchIndexer() *search.Indexer {
	a.indexOnce.Do(func() {
		a.indexer = search.NewIndexer(a.pages, a.searchB)
	})
	return a.indexer
}

// watchContentForSearch indexes pages through the page hooks, so a page saved by any code
// is indexed. The admin's handlers index the other content types themselves.
func (a *App) watchContentForSearch() {
	do := func(what string, work func() error) error {
		if a.closed.Load() {
			return nil // the hooks are process-wide, and outlive the app
		}
		if err := work(); err != nil {
			a.logger.Error("gotail: "+what, "error", err)
		}
		return nil
	}
	index := func(ctx context.Context, p *page.BasePage) error {
		return do("indexing a page for search", func() error { return a.searchIndexer().IndexPage(ctx, p) })
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	hooks.AfterUnpublish(index)
	hooks.AfterMove(func(ctx context.Context, p *page.BasePage, _, _ string) error {
		return do("indexing the pages below a moved page", func() error { return a.searchIndexer().AddressesChanged(ctx, p) })
	})
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		if p.ContentType == "" || p.ID == 0 {
			return nil
		}
		return do("dropping a page from the search index", func() error { return a.searchIndexer().Remove(ctx, p.ContentType, p.ID) })
	})
}

// rebuildSearchIndex indexes all content, unless that was finished once with this backend.
func (a *App) rebuildSearchIndex() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	built, err := a.searchIndexer().Built(ctx)
	if err == nil && !built {
		err = a.searchIndexer().Rebuild(ctx)
	}
	if err != nil {
		a.logger.Error("gotail: building the search index", "error", err)
	}
}

// mountPublicSite always mounts media and static files. It mounts pages, the sitemap and
// robots.txt only when a registered page type has a template.
func (a *App) mountPublicSite() {
	h := site.New(a.db, a.pages, a.mediaStore, a.cfg.StaticDir).UseCache(a.appCache).
		UseFavicon(adminFavicon()).
		UseEmbedded(a.cfg.Embed).
		UseFuncs(a.cfg.TemplateFuncs).
		UseVisits(a.newVisit).
		WithRedirects(a.redirects()).
		WithLogger(a.logger)
	if page.AnyPublicTemplate() {
		h.Register(a.mux)
		a.publicSite.Store(true)
	} else {
		h.RegisterAssets(a.mux)
	}
	a.siteH = h
	site.UseDefault(h)
	// Process-wide: what a template prints has no request context.
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Media:        a.mediaStore.Picture,
		Document:     a.resolveDocument,
		Snippet:      a.renderSnippet,
		Page:         a.resolvePage,
		PageInfo:     a.resolvePageInfo,
		DocumentType: a.resolveDocumentType,
		ImageType:    a.resolveImageType,
		Block:        h.RenderBlock,
		Context:      a.blockContext,
		Announce:     a.readTogether,
	})
}

// HasPublicSite reports whether a page type has a template, so that Setup mounted the site.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

func (a *App) resolveDocument(ctx context.Context, id uint) (string, string, error) {
	m := media.NewDocument()
	if err := together.First(a.db.WithContext(ctx), m, id); err != nil {
		return "", "", err
	}
	return m.Base().URL(), m.Base().Title, nil
}

func (a *App) renderSnippet(_ context.Context, table string, id uint) (template.HTML, error) {
	row, err := snippet.Find(table, id)
	if err != nil {
		return "", err
	}
	if out, found, err := a.siteH.RenderSnippet(table, row); found {
		return out, err
	}
	return snippet.RenderHTML(row), nil
}

func (a *App) readTogether(kind string, ids []uint) {
	table, ok := map[string]string{"page": page.BasePage{}.TableName(), "image": media.ImageTable(), "document": media.DocumentTable()}[kind]
	if !ok {
		table = kind // of a snippet
	}
	together.Note(a.db, table, ids)
}

func (a *App) resolvePageInfo(ctx context.Context, id uint) (string, bool, error) {
	var base page.BasePage
	if err := together.First(a.db.WithContext(ctx), &base, id); err != nil {
		return "", false, err
	}
	return base.ContentType, base.Live, nil
}

func (a *App) resolveDocumentType(ctx context.Context, id uint) (string, error) {
	m := media.NewDocument()
	err := together.First(a.db.WithContext(ctx), m, id)
	return m.Base().MimeType, err
}

func (a *App) resolveImageType(ctx context.Context, id uint) (string, error) {
	m := media.NewImage()
	err := together.First(a.db.WithContext(ctx), m, id)
	return m.Base().MimeType, err
}

// ReloadSite shows visitors at once what code has changed in the database: a site, a snippet,
// a setting. Without it that takes up to a minute.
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

func (a *App) resolvePage(ctx context.Context, id uint) (url, title string, err error) {
	var base page.BasePage
	if err := together.First(a.db.WithContext(ctx), &base, id); err != nil || !base.Live {
		return "", "", fmt.Errorf("page %d is not live", id)
	}
	return base.URL(), base.Title, nil
}

// ensureRootAndSite gives an empty page tree its abstract root, a published homepage and
// a default site. API-only projects need them too: page URLs are measured from the site.
func (a *App) ensureRootAndSite() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	registerRootPageType()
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
		if err := lookup.First(a.db.WithContext(ctx).Where("depth = 1"), &home); err != nil {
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
	shown := brand{site: a.cfg.SiteName, name: a.cfg.AdminName, logo: a.cfg.AdminLogo}
	spa := func(w http.ResponseWriter, r *http.Request) { serveSPA(w, r, shown, a.extras) }
	a.mux.HandleFunc("/admin/", spa)
	a.mux.HandleFunc("/admin", spa)
}

func (a *App) printStartup(w io.Writer, addr string) {
	base, at := a.publicBase(addr), ""
	front, _ := http.NewRequest(http.MethodGet, "/", nil)
	if _, answers := a.mux.Handler(front); answers != "" {
		at = " at " + base + "/"
	}
	fmt.Fprintf(w, "%s is running%s — the admin is at %s/admin/\n", a.cfg.SiteName, at, base)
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
func (a *App) Run(addr string) error { return a.RunWith(addr, a.Handler()) }

// RunWith is Run with a router of your own in front, which passes on to Handler what is GoTail's.
func (a *App) RunWith(addr string, handler http.Handler) error {
	if !a.setupDone.Load() {
		panic("gotail: the app is not prepared: call app.Setup() before app.Run()")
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
	handler = markPreviews(handler)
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
	a.closed.Store(true)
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
