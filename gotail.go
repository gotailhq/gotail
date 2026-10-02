// Package gotail is the top-level wiring for a GoTail application: one
// Config, one App, and Setup/Run. Application code registers its page types,
// snippets and settings on the app before calling Setup; everything else
// (database, stores, routes) is handled here.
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
	"github.com/gotailhq/gotail/site"
)

// Config configures a GoTail application.
type Config struct {
	// DB is the database the app runs on: your own handle, configured however the
	// project needs it (driver, pool, logger, plugins). Unset opens SQLite at
	// gotail.db, and only a database gotail opened itself is closed by App.Close.
	DB *gorm.DB
	// SiteName is the human-readable site name shown in the admin chrome.
	SiteName string
	// SecretKey is the project's signing secret: required, and meant to be random
	// rather than memorable. A missing key is refused; a short one is only warned
	// about, since a project already running with one should keep running.
	//
	// It keys the value a session records about its account's password, so a
	// password change ends other sessions and a copy of the sessions table is not
	// enough to forge one. Changing it ends every session.
	//
	// Features that need to sign something — password recovery links, one-time
	// URLs — will read it from here too. `gotail init` generates one;
	// `openssl rand -base64 48` makes another.
	SecretKey string
	// MediaDir is the on-disk directory for uploaded files; defaults to
	// "media". It is where the built-in storage backend puts files.
	MediaDir string
	// Storage stores uploaded files: set it to a media.StorageBackend of your own
	// (see core/media/storage.go). Unset uses
	// media.NewLocalBackend(cfg.MediaDir), and whichever is in use is what the
	// public URLs of images and documents are built from.
	Storage media.StorageBackend
	// Search indexes content and answers the admin's search: set it to a
	// search.SearchBackend of your own (see core/search/search.go). Unset uses
	// search.NewSimpleBackend(db).
	Search search.SearchBackend
	// Cache is the shared cache used by GoTail for derived state. Unset uses an
	// in-memory cache local to the process.
	Cache cache.Cache
	// AdminScripts are URLs loaded on every admin page, after the framework's own
	// code and whatever a library registered with RegisterAdminScript.
	// AdminStyles is the same for style sheets. An entry may be a path this app
	// serves or an absolute URL.
	AdminScripts []string
	AdminStyles  []string
	// MaxUploadSize is the largest file an upload may carry, in bytes. Unset (0)
	// uses media.DefaultMaxUploadSize (32 MiB); a negative value removes the
	// limit, for a project that really does want multi-gigabyte uploads.
	//
	// Uploads are read into memory before they are stored — the bytes are sniffed
	// for a type and hashed — so this is what keeps a single request from deciding
	// how much memory the process needs. An oversized upload is refused with 413
	// rather than buffered and then rejected.
	MaxUploadSize int64
	// LoginRateLimitMax is how many consecutive failed sign-ins an account is
	// allowed before it must wait. Unset (0) uses admin.LoginRateLimitMax (5).
	//
	// The wait doubles with each further failure up to a two-minute ceiling, and a
	// correct password clears it at once — so this delays a guesser without ever
	// locking an account out. A per-address limit sits behind it (20 failures),
	// which is what stops one attacker from spreading guesses over many accounts.
	// History and delays live in memory: a restart clears them, and the audit log
	// keeps the durable record of what was attempted.
	LoginRateLimitMax int
	// DisableLoginRateLimit turns failed-sign-in throttling off entirely, for a
	// deployment that stops guessing somewhere in front of the application — a
	// firewall, a load balancer, a VPN. Nothing is delayed and no history is
	// kept; attempts are still recorded in the audit log, so turning throttling
	// off does not turn the record of what was attempted off with it.
	DisableLoginRateLimit bool
	// StaticDir is the on-disk directory of the project's static assets
	// (CSS/JS/images referenced by page templates), served at /static/*;
	// defaults to "static".
	StaticDir string
	// BaseURL is the public base URL of the site (used in sitemap/robots and
	// media URLs); defaults to "".
	BaseURL string
	// AuditRetentionDays is how long the admin audit log is kept. Unset (0) uses
	// DefaultAuditRetentionDays; a negative value keeps every entry forever. The
	// purge runs once at startup and then daily, in the background.
	AuditRetentionDays int
	// DisableAudit turns the admin audit log off: nothing is recorded, Settings
	// offers no Audit log section, and the audit API answers 404. The zero value
	// keeps the log on, which is what a project wants unless it has its own
	// trail; entries already stored are left untouched, so turning it back on
	// shows them again. AuditRetentionDays is ignored while it is set.
	DisableAudit bool
	// DisableRedirects turns redirects off: nothing consults them when a path
	// resolves to no live page, Settings offers no Redirects section, and the
	// redirects API answers 404. The zero value keeps them on. Stored redirects
	// are left untouched, so turning the feature back on serves them again —
	// which also means a project that never creates any pays for one table and
	// nothing else.
	DisableRedirects bool
	// RevisionMaxPerObject is how many revisions are kept per object (a page or
	// a snippet): the newest ones win and the rest are deleted. Unset (0) uses
	// DefaultRevisionMaxPerObject; a negative value keeps every revision.
	RevisionMaxPerObject int
	// Debug prints a line to stdout for every request (method, path, status,
	// duration) and keeps the framework's own informational logging, which is
	// otherwise held back to warnings and errors.
	Debug bool
	// AuthUserModel lets the project bring its own account model: embed
	// auth.User, add the fields the project needs and name the table.
	//
	//	type Account struct {
	//	    auth.User
	//	    JobTitle string         `json:"job_title"`
	//	    Avatar   media.ImageRef `json:"avatar"`
	//	}
	//
	//	func (Account) TableName() string { return "accounts" }
	//
	//	gotail.New(gotail.Config{..., AuthUserModel: &Account{}})
	//
	// The model decides which table accounts live in, so it has to be named
	// here, before the database is migrated. Sign-in, sessions, groups and
	// every account screen follow it; the base fields (email, password, name,
	// role, flags, timestamps) keep their meaning, and fields the model adds are
	// edited on the account screens through the same reflective form builder
	// that pages and snippets use. Without one, accounts stay in the built-in
	// users table. Changing it on a project that already has accounts is a data
	// migration, not a config change.
	AuthUserModel auth.UserModel
	// ImageModel lets the project bring its own image model. Embed media.Image,
	// add the fields the project needs and name the table:
	//
	//	type MediaImage struct {
	//	    media.Image `gorm:"embedded"`
	//	    Credit      *string `json:"credit" label:"Credit"`
	//	}
	//
	//	func (MediaImage) TableName() string { return "media_images" }
	//
	//	gotail.New(gotail.Config{..., ImageModel: &MediaImage{}})
	//
	// Uploads, the library screens, image choosers and ImageRef fields all follow
	// it, and the fields it adds are edited on the image screen through the same
	// reflective form builder pages and snippets use. Renditions need nothing:
	// they are image id + filter spec rows in the framework's table, so they keep
	// working with whatever model is registered.
	ImageModel media.ImageModel
	// DocumentModel is the same arrangement for the document library: embed
	// media.Document, add fields, name the table.
	DocumentModel media.DocumentModel
}

// DefaultAuditRetentionDays is how long audit entries are kept when Config does
// not say otherwise (Config.AuditRetentionDays of 0).
const DefaultAuditRetentionDays = 7

// DefaultRevisionMaxPerObject is how many revisions are kept per page or snippet
// when Config does not say otherwise (Config.RevisionMaxPerObject of 0). Every
// save of every page and snippet adds a row, so history is bounded by default:
// fifty versions of one object is far more than an editor scrolls through.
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
	// extRoutes are extension endpoints registered before the admin was built;
	// mountAdmin mounts them.
	extRoutes []extRoute
	adminSrv  *admin.Server
	siteH     *site.Handler
	logger    *slog.Logger
	ownsDB    bool
	stopAudit chan struct{} // closes to stop the audit retention job
	// indexer is the search index's writer, built on first use (see
	// searchIndexer) because the admin server wants it while the app is still
	// being assembled.
	indexOnce sync.Once
	indexer   *search.Indexer
	// addr is the address Run was told to listen on, used by the startup report
	// to name the public URL.
	addr string
	// fallbacksWired records that the SPA's routes are registered, so the
	// fallback is wired once even though Setup and Run both ask for it.
	fallbacksWired atomic.Bool
	// setupDone records that Setup ran, which makes it safe to call from both
	// the application and Run.
	setupDone atomic.Bool
	// publicSite reports whether the public site is mounted, i.e. whether at
	// least one registered page type declared a template (see Setup).
	publicSite atomic.Bool
	// defaultSite caches the default site and its root page (see siteAndRoot),
	// which every URL-producing path needs.
	defaultSite atomic.Pointer[siteRoot]
}

// DefaultAdminCSP is the admin's policy when Config says nothing. It describes
// this admin exactly: one bundle and one stylesheet, both from this origin.
// Inline styles are allowed because the admin styles elements directly — that
// is also what keeps a browser extension's injected CSS working. Inline script
// is not, which is the part that matters: the rich text editor renders stored
// HTML into the page. The public site gets no policy, since only the project
// knows what its templates load.
const DefaultAdminCSP = "default-src 'self'; script-src 'self'; script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; " +
	"connect-src 'self' ws:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"

// SecretKeyMinLength is the length past which New stops warning about the
// secret. It is a floor on guessing, not a quality bar: 32 bytes of randomness is
// a different thing from 32 characters that spell something, and only the project
// knows which it has.
const SecretKeyMinLength = 32

// checkSecretKey refuses a configuration with no secret at all.
//
// The key is not used yet — GoTail's session tokens are random and stored by
// hash, so they need no signing (see core/auth) — but a project that ships
// without one would find out only when the first feature that signs something
// arrived, in production, and rotating it then would invalidate whatever it had
// signed. A missing key is a mistake; a short one is a judgement call, and gets a
// warning rather than a refusal (see warnSecretKey).
func checkSecretKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("gotail: Config.SecretKey is required and is empty; " +
			"generate one (openssl rand -base64 48) rather than inventing one")
	}
	return nil
}

// warnSecretKey says so when the secret is shorter than it should be. It does not
// refuse: a project already running with a short key should keep running, and a
// refusal would turn a security nudge into an outage.
func (a *App) warnSecretKey(key string) {
	if len(key) >= SecretKeyMinLength {
		return
	}
	a.logger.Warn("gotail: Config.SecretKey is shorter than it should be",
		"length", len(key), "minimum", SecretKeyMinLength,
		"hint", "openssl rand -base64 48")
}

// New opens the database, migrates all core tables, and builds the stores
// from the explicit Config. Register page types, snippets and settings on the
// app before calling Setup, which migrates the tables they own.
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
	// The account, image and document models decide which tables their rows live
	// in, so they are settled before anything is migrated. Naming none restores
	// the built-in ones, which is also what keeps a process that builds several
	// apps (a test suite) from inheriting the previous app's models.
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

	// Core tables.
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
	// The audit log: every admin action is recorded here (see admin/audit.go for
	// what is written and Settings → Audit log for reading it).
	if err := audit.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	// The redirects table is migrated either way, so turning the feature off and
	// on again does not take the stored redirects with it.
	if err := redirect.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	// Sessions live in the database too, so restarting the server does not sign
	// everyone out.
	if err := auth.Migrate(db); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}

	// Ties each session to its account's password, so changing a password ends
	// other sessions. This is the only thing the secret is used for so far.
	sessions := auth.NewStore(db, 0)
	sessions.Configure(auth.NewUserStore(db), cfg.SecretKey)
	enforcer := rbac.NewEnforcer()
	// The cache holds what the framework derives from the database. Without one,
	// each process keeps its own, which is all a single instance needs.
	appCache := cfg.Cache
	if appCache == nil {
		appCache = cache.NewMemory()
	}
	pages := page.NewStore(db).UseCache(appCache)
	// Pages know their own public URL (BasePage.GetURL / GetAbsoluteURL). A
	// page read through the store resolves the site root as it is read; a page
	// read with plain GORM falls back to these process-wide defaults.
	pages.SetBaseURL(cfg.BaseURL)
	page.UseDefaultDB(db)
	page.UseDefaultCache(appCache)
	rbac.UseDefaultCache(appCache)
	page.SetDefaultBaseURL(cfg.BaseURL)
	// Uploaded files go through the configured backend; the disk one otherwise.
	// The backend is also what a stored image or document asks for its public URL
	// (media.Image.URL), which is why it is installed process-wide the way the
	// page defaults above are.
	storage := cfg.MediaStorage()
	media.UseDefaultStorage(storage)
	mediaStore := media.NewStore(db, storage)
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{i18n.DefaultLocale: {}})

	// The search backend answers the admin's search and does the indexing. The
	// simple one is built here because it needs the database; a backend that
	// does not (an HTTP service) is used as it comes.
	searchBackend := cfg.Search
	if searchBackend == nil {
		searchBackend = search.NewSimpleBackend(db)
	}

	// What the admin loads besides the framework's own bundle. Debug serves those assets
	// under their registered names, revalidated instead of versioned.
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

// MediaStorage is the backend uploaded files are stored with: Storage when the
// project set one, the disk backend under MediaDir otherwise. The app uses it, and
// a project building its own store over the same files should use it too, so the
// two cannot disagree.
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

// defaultDatabasePath is where the app's own SQLite database lives, when the
// project brought none.
const defaultDatabasePath = "gotail.db"

// database is the handle the app runs on: the project's own handle, or SQLite at
// defaultDatabasePath.
func (c Config) database() (*gorm.DB, error) {
	if c.DB != nil {
		return c.DB, nil
	}
	return gorm.Open(sqlite.Open(defaultDatabasePath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

// SetLogger replaces the logger used for internal failures (a message that
// could not be recorded, an audit entry that could not be stored). Configuration
// is code, so a project that wants structured output builds the logger and hands
// it over before Run.
func (a *App) SetLogger(l *slog.Logger) {
	if l != nil {
		a.logger = l
		if a.adminSrv != nil {
			a.adminSrv.SetLogger(l)
		}
	}
}

// defaultLogger is the logger an app runs with when the project supplies none:
// the standard one, held back to warnings and errors unless Config.Debug asks
// for the running commentary — the daily audit purge and revision trim say what
// they did, and that is extra output rather than something wrong. A logger
// installed with SetLogger is used as it comes.
func defaultLogger(debug bool) *slog.Logger {
	l := slog.Default()
	if debug {
		return l
	}
	return slog.New(quiet{Handler: l.Handler()})
}

// quiet drops records below warnings. It wraps the handler instead of guarding
// each call, so a line added later is quiet by default too.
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

// StartAuditRetention deletes audit entries older than the retention window,
// once immediately and then daily, until Close stops it. Entries are kept for
// DefaultAuditRetentionDays unless Config says otherwise; a negative
// AuditRetentionDays keeps them forever.
//
// Run calls this; an application that serves the App engine itself (instead of
// calling Run) should call it too, once the database is ready.
//
// Short retention trades history for a small table. An audit log is also the
// trail you want after an incident, so a project with stricter needs should
// raise it (or set it negative and prune outside goTail, where rows can be
// archived first).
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

	// The first pass runs now rather than in the goroutine, so a caller (and a
	// test) can rely on the purge having happened once it returns.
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

// revisionMaxPerObject resolves the configured per-object cap, applying the
// default when Config says nothing. It is what both the startup pass and the
// admin (which trims as each revision is recorded) use, so the two agree.
func (a *App) revisionMaxPerObject() int {
	if a.cfg.RevisionMaxPerObject == 0 {
		return DefaultRevisionMaxPerObject
	}
	return a.cfg.RevisionMaxPerObject
}

// PruneRevisions brings stored history within the configured limit: each object
// keeps at most RevisionMaxPerObject revisions, newest first. Run calls it once at
// startup, which is when it matters — rows written before the limit was set (or
// before this feature existed) are brought in line. From then on the admin
// applies the same cap as each revision is recorded, so it holds without a
// background job.
//
// There is one limit, a count, and nothing ages out on its own: a project that
// wants every revision keeps DefaultRevisionMaxPerObject raised or set negative
// (which makes this a no-op).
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

// pruneSessions drops the sessions that expired while the server was not
// running. They are refused on sight anyway; this is what stops the table
// carrying a row for every browser that was closed and never opened again.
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

// DB exposes the underlying database (for application migrations and
// programmatic access).
func (a *App) DB() *gorm.DB { return a.db }

// Mux exposes the application's router after setup. It is a plain
// http.ServeMux, so a project registers its own routes with the standard
// library's patterns and mounts whatever it likes — including a router of its
// own, since every router is an http.Handler:
//
//	mux := app.Mux()
//	mux.HandleFunc("GET /api/articles/{id}", getArticle)
//	mux.Handle("/api/", ginEngine) // gin's engine is an http.Handler too
func (a *App) Mux() *http.ServeMux { return a.mux }

// Handler exposes the whole application as an http.Handler (used by Run, and by
// an application that serves goTail under its own server), with the security
// headers already applied (see withSecurityHeaders).
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(a.withStore(a.mux)) }

// withStore puts the media store in the request context, so anything a handler
// renders or queries can ask an image record for a rendition (media.WithStore).
func (a *App) withStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(media.WithStore(r.Context(), a.mediaStore)))
	})
}

// withSecurityHeaders adds the response headers that keep a browser from
// misbehaving, in one place, for everything the app serves.
//
// The set is small on purpose. No content security policy is set: the public
// site renders whatever a project's templates contain, and a policy that broke
// them would be worse than none. Framing is refused outright — an admin screen in
// someone else's frame is a clickjacking target, and nothing here is meant to be
// embedded.
func (a *App) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header() // A browser must not guess: an uploaded file served as text/html is a
		// script running on this origin.
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Keep the path and query out of the Referer a third party sees; the
		// origin still goes, which is what cross-origin links need.
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// Only over HTTPS: sending it on plain HTTP is meaningless, and it would
		// pin a browser to a scheme the deployment is not using.
		if strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// Config returns the configuration the App was built with.
func (a *App) Config() Config { return a.cfg }

// RegisterPageType registers a page type on this app; call it before Setup,
// which migrates the type's own storage table, rebuilds the view that reads it
// as one table, and bootstraps the homepage from the first registered type.
//
// A type that declares no TemplatePath renders nothing (see
// page.HasPublicTemplate): the admin edits it and the project's code reads it,
// and if no registered type declares one, Setup leaves the public site off
// altogether.
func (a *App) RegisterPageType(p page.PageInterface) { page.RegisterPageType(p) }

// RegisterSnippet registers a snippet type on this app; call it before Setup,
// which migrates the registered snippet tables. All admin presentation
// metadata (display name, icon, description) comes from the model itself via
// DisplayName() and Meta() (see snippet.SnippetMeta).
func (a *App) RegisterSnippet(s snippet.SnippetInterface) {
	snippet.RegisterSnippet(s)
}

// RegisterSetting registers a singleton setting type on this app; call it
// before Setup, which migrates the registered setting tables. Each
// registered type has at most one editable row, managed under Settings in the
// admin — the place for project-specific configuration values. All admin
// presentation metadata (display name, icon, description) comes from the model
// itself via DisplayName() and Meta() (see setting.SettingMeta).
func (a *App) RegisterSetting(s setting.SettingInterface) {
	setting.RegisterSetting(s)
}

// ErrSuperuserExists is returned by CreateSuperuser when a superuser account
// already exists; like the /admin/setup welcome page, it can only ever create
// the first one.
var ErrSuperuserExists = errors.New("gotail: superuser already exists")

// CreateSuperuser creates a superuser account programmatically — for seeding
// or code-based setups where the welcome page is not used (no terminal
// access). It returns ErrSuperuserExists if any superuser already exists.
// A successful creation also clears the one-time setup token, so the
// /admin/setup endpoint can never outlive the first admin.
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

// Setup prepares the application to serve, from what has been registered on
// it: it migrates the tables of the registered snippet and setting types, the
// per-type storage table of every registered page type and the views that read
// a page as one flat table, builds and mounts the admin JSON API at
// /admin/api/*, prepares the page tree (an abstract root, a homepage when the
// tree is empty, a default site pointing at it), and wires the public site and
// the embedded React SPA on the same router.
//
// It is the one call an application makes after registering, and it is
// explicit on purpose: this is where the database is migrated, so it happens
// because the application said so and not as a side effect of Run listening.
// Calling it twice is a no-op.
//
// Registration is the whole input: Setup mounts public page rendering only
// when at least one registered page type declares a template (see
// HasPublicSite). A project whose page types all leave TemplatePath empty is
// served by its own JSON API — the admin still mounts, the tree and site are
// still bootstrapped so pages keep their URLs, and /media/* and /static/*
// stay served — but nothing claims the root path, so the project's own routes
// decide what the public sees. That is the point of registering no template:
// goTail stops rendering your site and leaves it to you.
//
// Order matters in one direction only: page types, snippets and settings have
// to be registered first, and routes the project registers itself are best
// added after Setup, when the framework's own are in place.
func (a *App) Setup() {
	if !a.setupDone.CompareAndSwap(false, true) {
		return
	}

	// Tables owned by the registered types.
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

	// The tree and the default site are not part of the public site: the
	// admin needs them to list and edit pages and to print their URLs, and an
	// API-only project needs them for the same reason.
	if err := a.ensureRootAndSite(); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}

	a.watchContentForSearch()
	a.rebuildSearchIndex()

	a.mountAdmin()
	a.mountPublicSite()
	a.setupNoRoute() // the SPA under /admin/, after the API's own routes
}

// mountAdmin builds the admin server and mounts its JSON API. The React SPA
// that consumes it is served for every other /admin/* path from the embedded
// bundle (frontend/dist) by setupNoRoute.
func (a *App) mountAdmin() {
	srv := admin.NewServer(a.db, a.sessions, a.enforcer, a.pages, a.mediaStore, a.catalog, a.cfg.SiteName,
		a.searchIndexer(), a.redirects())
	srv.SetLogger(a.logger)
	srv.SetAuditEnabled(!a.cfg.DisableAudit)
	srv.SetRedirectsEnabled(!a.cfg.DisableRedirects)
	// The session cookie is Secure when the site is served over HTTPS, which is
	// what BaseURL says. A plain-HTTP development server keeps a cookie a browser
	// will actually return.
	srv.SetSecureCookies(strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://"))
	// The media store reads a whole upload into memory, so its ceiling is the one
	// that counts; the admin is given the same number so it can refuse an
	// oversized upload at the request rather than after buffering it.
	a.mediaStore.SetMaxUploadSize(a.cfg.MaxUploadSize)
	a.mediaStore.SetLogger(a.logger)
	srv.SetMaxUploadSize(a.cfg.MaxUploadSize)
	if a.cfg.DisableLoginRateLimit {
		srv.SetLoginRateLimitEnabled(false)
	} else {
		srv.SetLoginRateLimit(a.cfg.LoginRateLimitMax)
	}
	// Resolved here, not raw: the admin trims each object as revisions are
	// recorded, so it needs the default applied too.
	srv.SetRevisionMaxPerObject(a.revisionMaxPerObject())
	srv.Mount(a.mux)
	for _, r := range a.extRoutes {
		srv.HandleExtension(r.name, r.perm, r.handler)
	}
	a.extRoutes = nil
	a.adminSrv = srv
}

// redirects returns the redirect store, or nil when the project turned the
// feature off — which is what makes every other layer's "no store, no lookups"
// check work without a flag of its own.
func (a *App) redirects() *redirect.Store {
	if a.cfg.DisableRedirects {
		return nil
	}
	return redirect.NewStore(a.db)
}

// Redirects exposes the redirect store for a project's own routes: resolving a
// path by hand is what a headless project needs, since nothing serves URLs for
// it. It is nil when Config.DisableRedirects is set.
func (a *App) Redirects() *redirect.Store { return a.redirects() }

// Search exposes the application's search backend, so a project's own screens
// can search the same index the admin does (SearchIndexer is what writes it).
func (a *App) Search() search.SearchBackend { return a.searchB }

// SearchIndexer exposes the writer half of search: it indexes one object, drops
// one, or rebuilds the whole index. The admin uses it as content is saved; a
// project that writes content through its own code should too, or its rows go
// unindexed until the next start.
func (a *App) SearchIndexer() *search.Indexer { return a.searchIndexer() }

// searchIndexer returns the app's indexer, building it on first use. Lazy
// because the admin server needs it while the app is being assembled, which is
// before the page tree it indexes has been prepared.
func (a *App) searchIndexer() *search.Indexer {
	a.indexOnce.Do(func() {
		a.indexer = search.NewIndexer(a.db, a.searchB)
	})
	return a.indexer
}

// watchContentForSearch keeps the search index in step with the content the
// admin saves.
//
// Pages need no per-handler code: every write to the page tree goes through
// page.Store, which already runs hooks, so one registration covers the admin, a
// project's own code and anything else that saves a page. The other content
// types are written by their own handlers (core has no common save path for
// them), so those call the indexer themselves.
//
// A page's own fields are not on the *BasePage the hook carries — they live in
// the type's extras table — which is why the indexer materializes the page
// rather than reading the argument.
func (a *App) watchContentForSearch() {
	// The index mirrors saved and published pages, and forgets deleted ones. It
	// registers exactly as an application would: the framework uses the API it
	// hands out.
	index := func(ctx context.Context, p *page.BasePage) error {
		if err := a.searchIndexer().IndexPage(ctx, p); err != nil {
			// Search is a convenience: content that saved successfully must not
			// be reported as failed because indexing it was not.
			a.logger.Error("gotail: indexing a page for search", "error", err)
		}
		return nil
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	// Unpublishing changes nothing about the content and everything about
	// the page, so a mirrored copy has to be rewritten here too — a page
	// taken offline would otherwise still be reported as live.
	hooks.AfterUnpublish(index)
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		if p.ContentType == "" || p.ID == 0 {
			return nil
		}
		// Removal works from the row's own type and id, so it still works for a
		// page that can no longer be loaded.
		if err := a.searchIndexer().Remove(ctx, p.ContentType, p.ID); err != nil {
			a.logger.Error("gotail: dropping a page from the search index", "error", err)
		}
		return nil
	})
}

// rebuildSearchIndex fills an empty index. A project that had content before
// search existed has none, so the first start after upgrading does the work;
// afterwards the index is kept current as content is saved, and a start costs
// one count query. A start that finds an empty index — a fresh database, or a
// project that deleted everything — is the one place a full pass can run
// without a request waiting on it.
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

// mountPublicSite wires what the public site serves, and only what it serves:
//
//   - always, /media/* and /static/*, because the admin's own screens point
//     at stored media and a project's own handlers and pages reference its
//     static files;
//   - only when a registered page type renders a page, the SEO endpoints, page
//     serving at every remaining path, and the process-wide resolvers that
//     template rendering needs to turn a stored snippet, image or page id into
//     something printable.
//
// The result is recorded in publicSite; nothing else in the framework switches
// on it, so a project that changes its mind later is a project that gives a
// page type a template and restarts.
func (a *App) mountPublicSite() {
	h := site.New(a.db, a.pages, a.mediaStore, a.cfg.StaticDir, a.cfg.BaseURL).UseCache(a.appCache).
		// The icon for /favicon.ico when the project has none of its own.
		UseFavicon(adminFavicon()).
		WithRedirects(a.redirects()).
		// Somewhere to report what a visitor cannot be told: a 500's cause, a
		// template that does not parse, an error page falling back.
		WithLogger(a.logger)
	if page.AnyPublicTemplate() {
		h.Register(a.mux)
		a.publicSite.Store(true)

		// Install process-wide fallback resolvers so template rendering
		// ({{.Body.Content}}), which cannot carry a request context, can still
		// resolve media, documents, snippets and pages referenced by blocks.
		streamfield.SetDefaultResolvers(streamfield.DefaultResolvers{
			Media:    a.resolveMedia,
			Document: a.resolveDocument,
			Snippet:  a.renderSnippet,
			Page:     a.resolvePageURL,
			// Answers about a reference, for the choosers that declare what
			// they accept (see blocks.RegisterPageChooser).
			PageInfo:     a.resolvePageInfo,
			DocumentType: a.resolveDocumentType,
			ImageType:    a.resolveImageType,
		})
	} else {
		h.RegisterAssets(a.mux)
	}
	a.siteH = h
}

// HasPublicSite reports whether Setup mounted public page rendering, which it
// does when at least one registered page type declares a template. When it is
// false the process is API-only: the admin, the project's own routes and the
// JSON API answer, and pages have no public URL — GetURL still returns the
// path a template would have been served at, for a client that renders the
// content itself.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

// APIOnly is the inverse of HasPublicSite, named for the case it describes: no
// registered page type declared a template, so goTail serves the admin and the
// project's own routes and leaves public rendering to the project.
func (a *App) APIOnly() bool { return !a.publicSite.Load() }

// resolveMedia resolves an image ID to its public file URL and the alt text
// stored on the record.
func (a *App) resolveMedia(ctx context.Context, id uint) (string, string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", "", err
	}
	return img.URL(), img.AltText, nil
}

// resolveDocument resolves a document ID to its public file URL and title.
// Documents live in their own table — the registered document model's — and
// image records are accepted as a fallback for media referenced before the
// Document model landed.
func (a *App) resolveDocument(ctx context.Context, id uint) (string, string, error) {
	if doc, err := a.mediaStore.GetDocument(ctx, id); err == nil {
		return doc.URL(), doc.Title, nil
	}
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", "", err
	}
	return img.URL(), img.Title, nil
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

// resolveAnswer resolvers: what a reference points at, rather than where it
// goes. A constrained chooser checks a stored id against its own rules before
// emitting anything, and these are where the answer comes from.

// resolvePageInfo reports a page's content type and whether it is published.
func (a *App) resolvePageInfo(ctx context.Context, id uint) (string, bool, error) {
	base, err := a.pages.GetPage(ctx, id)
	if err != nil {
		return "", false, err
	}
	return base.ContentType, base.Live, nil
}

// resolveDocumentType reports a document's MIME type. Documents live in their
// own table; an image record is accepted as a fallback, the same way
// resolveDocument accepts one.
func (a *App) resolveDocumentType(ctx context.Context, id uint) (string, error) {
	if doc, err := a.mediaStore.GetDocument(ctx, id); err == nil {
		return doc.MimeType, nil
	}
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", err
	}
	return img.MimeType, nil
}

// resolveImageType reports an image's MIME type.
func (a *App) resolveImageType(ctx context.Context, id uint) (string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", err
	}
	return img.MimeType, nil
}

// ReloadSite drops the cached default site and root page. It is called for you
// when a site changes through page.Store (see page.Store.SiteStamp). It exists
// code that edits the sites table directly with SQL, which bypasses that
// counter.
func (a *App) ReloadSite() {
	a.defaultSite.Store(nil)
}

// SiteRoot returns the default site and the page that serves "/" for it. A
// project with several sites resolves the site per request instead
// (page.Store.FindSiteForRequest); this is the single-site case, which is what
// the public site, the admin's URLs and the JSON API all need.
//
// Pages read through the store already know their own URL
// (BasePage.GetURL); SiteRoot is for code that needs the root page itself —
// listing its children, for instance.
func (a *App) SiteRoot(ctx context.Context) (*page.Site, *page.BasePage, error) {
	return a.siteAndRoot(ctx)
}

// siteAndRoot resolves and caches the default site's root page. Both are
// process-stable in practice — a site's root is set in the admin, not per
// request — and every URL-producing path needs them, so a hit costs one atomic
// load. The cache is keyed by page.Store.SiteStamp, so a site created,
// edited or deleted in the admin is picked up on the next call rather than
// serving stale URLs.
func (a *App) siteAndRoot(ctx context.Context) (*page.Site, *page.BasePage, error) {
	stamp := a.pages.SiteStamp(ctx)
	if v := a.defaultSite.Load(); v != nil && v.stamp == stamp {
		return &v.site, &v.root, nil
	}
	site, err := a.pages.FindDefaultSite(ctx)
	if err != nil {
		return nil, nil, err
	}
	root, err := a.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		return nil, nil, err
	}
	a.defaultSite.Store(&siteRoot{stamp: stamp, site: *site, root: *root})
	return site, root, nil
}

// siteRoot is the cached default site and its root page, tagged with the
// stamp it was read at.
type siteRoot struct {
	stamp string
	site  page.Site
	root  page.BasePage
}

// resolvePageURL resolves a page ID to its public URL path (relative to the
// default site's root).
func (a *App) resolvePageURL(ctx context.Context, id uint) (string, error) {
	base, err := a.pages.GetPage(ctx, id)
	if err != nil || !base.Live {
		return "", fmt.Errorf("page %d is not live", id)
	}
	if _, root, err := a.siteAndRoot(ctx); err == nil {
		return page.RelativeURL(root.Path, base.Path), nil
	}
	// No site yet: measure from the top of the tree, as GetURL does.
	return page.RelativeURL(page.Ltree(page.RootPath), base.Path), nil
}

// ensureRootAndSite prepares the tree for serving: it registers the abstract
// root type, migrates legacy trees to the abstract-root layout, ensures the
// abstract root and (when no top-level page exists yet) a published homepage
// of the first registered page type that renders one, and creates the default
// site pointing at that homepage when no site exists yet.
//
// It runs for every project, API-only ones included, because the tree and the
// site are what pages are stored in and what their URLs are measured from —
// the admin's page screens and a project's own queries need both, whether or
// not goTail serves the pages itself. A project that registers no page type at
// all gets the root and nothing else: there is nothing to put under it, and no
// homepage to point a site at.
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
			// No app page type is registered: the project manages snippets,
			// settings or its own tables and has no content tree. The root is
			// still there for the day it registers one.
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
		// Nothing to point a site at: an abstract root is not servable, and a
		// Site whose root is not a real page is what site.toRootPath rejects.
		return nil
	}
	return a.pages.EnsureDefaultSite(ctx, hostFromBaseURL(a.cfg.BaseURL), homeID)
}

// registerRootPageType registers the hidden abstract root once per process.
//
// The registry holds one prototype per content type and refuses a second
// registration, while the root is registered by whichever app prepares the
// shared tree first — a process that builds two apps (a test suite, mostly)
// must not panic over the framework's own type. Registering a page type twice
// on purpose stays an error: that one is the application's.
func registerRootPageType() {
	if _, ok := page.LookupPageType(page.RootPageContentType); ok {
		return
	}
	page.RegisterPageType(&page.RootPage{})
}

// bootstrapPageType picks the type of the homepage the first start creates:
// the first registered type that renders a page, so a project that also
// registers API-only types still gets a homepage it can look at. When no type
// renders one, the first registered type wins anyway — an API-only project
// still gets a homepage to read through its own API and to hang its other
// pages under.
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

// hostFromBaseURL extracts the hostname from a base URL like
// "https://example.com"; empty input yields "localhost".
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

// setupNoRoute wires the fallback route that is not part of the API: the
// embedded React SPA under /admin/, which then routes client-side. The mux
// picks the most specific pattern, so the API and media routes are unaffected by
// the order things are registered in — no fallback juggling needed. It is
// idempotent, and Setup wires it once the admin's own routes are in place: it
// has to come after them, or the SPA would answer for the API too.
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

// publicBase is the URL the server is reachable at: Config.BaseURL when it is
// set, otherwise the address it listens on.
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

// logRequests prints one line per request to w: time, method, path, status and
// duration. The path is logged without its query string.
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

// Run starts the HTTP server on addr and blocks until SIGINT/SIGTERM. Setup
// has to have run: Run serves what Setup prepared and fails loudly when
// nothing did, rather than migrating tables and bootstrapping a tree as a side
// effect of listening. It says where to go — the site, the admin, and the
// one-time setup link for the first admin account when there is none yet — and
// with Config.Debug set it logs every request.
func (a *App) Run(addr string) error {
	if !a.setupDone.Load() {
		panic("gotail: Run needs a prepared app; call app.Setup() before app.Run()")
	}
	a.addr = addr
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
	srv := &http.Server{Addr: addr, Handler: handler}

	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		fmt.Println("Stopping the server…")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// setupLink returns the first-admin setup URL when no superuser exists yet,
// arming the admin server's one-time setup token in the process. The token is
// random and only ever printed to stdout, so the endpoint stays closed to
// anyone who has not seen the startup output. It returns "" when a superuser
// already exists (or no admin server was set up).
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

// setupToken returns the one-time token that authorises creating the first admin
// account.
//
// It is the bootstrap credential — whoever presents it becomes a superuser — so
// it gets the same entropy as a session token rather than a short "handy" one.
// It is only ever printed to stdout, and it stops being accepted once a superuser
// exists, but a short token would be guessable for as long as the process sits
// there waiting for someone to click the link.
func setupToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// Close stops background jobs and releases the database, when the app opened it.
// A database the project passed in is left open: it is the project's, and may be
// shared with models of its own.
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
