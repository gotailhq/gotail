// Package gotail is a CMS framework: a project describes its content as Go structs, and gets
// an admin with drafts, reviews and a media library, and a public site from its templates.
//
// Register page types, snippets and settings on an App, call Setup, then Run.
package gotail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"

	"gorm.io/gorm"

	"gotail.org/admin"
	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/migrate"
	"gotail.org/internal/together"
	"gotail.org/site"
)

// App is a running GoTail application.
type App struct {
	cfg        Config
	db         *gorm.DB
	mux        *http.ServeMux
	sessions   *auth.Store
	enforcer   *rbac.Enforcer
	pages      *page.Store
	mediaStore *media.Store
	search     *search.Indexer
	appCache   cache.Cache
	extras     *adminExtras
	// extRoutes are extension routes registered before Setup.
	extRoutes  []extRoute
	adminSrv   *admin.Server
	siteH      *site.Handler
	logger     *slog.Logger
	previewAt  *url.URL // Config.PreviewURL, or nil
	ownsDB     bool
	stopAudit  chan struct{} // closes to stop the audit retention job
	setupDone  atomic.Bool
	closed     atomic.Bool
	publicSite atomic.Bool
}

var running atomic.Pointer[App]

// GetApp is the running app, for code that has no Request.
func GetApp() *App {
	if app := running.Load(); app != nil {
		return app
	}
	panic("gotail: GetApp needs gotail.New first")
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
	cfg.SiteName = cmp.Or(cfg.SiteName, cfg.AdminName, "GoTail")
	cfg.MediaDir = cmp.Or(cfg.MediaDir, "media")
	cfg.StaticDir = cmp.Or(cfg.StaticDir, "static")
	cfg.MaxUploadSize = cmp.Or(cfg.MaxUploadSize, media.DefaultMaxUploadSize)
	cfg.LoginRateLimitMax = cmp.Or(cfg.LoginRateLimitMax, admin.LoginRateLimitMax)
	cfg.AuditRetentionDays = cmp.Or(cfg.AuditRetentionDays, DefaultAuditRetentionDays)
	cfg.RevisionMaxPerObject = cmp.Or(cfg.RevisionMaxPerObject, DefaultRevisionMaxPerObject)
	// These models name their tables, so they are set before anything is migrated.
	auth.RegisterUserModel(cfg.AuthUserModel)
	media.RegisterImageModel(cfg.ImageModel)
	media.RegisterDocumentModel(cfg.DocumentModel)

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
	storage := cfg.Storage
	if storage == nil {
		storage = media.NewLocalBackend(cfg.MediaDir)
	}
	mediaStore := media.NewStore(db, storage)
	mediaStore.SetMaxUploadSize(cfg.MaxUploadSize)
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
		search:     search.NewIndexer(pages, searchBackend),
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

func (a *App) DB() *gorm.DB { return a.db }

// Pages creates, changes and publishes pages from your own code, as the admin does.
func (a *App) Pages() *page.Store { return a.pages }

// Media is the library of images and documents.
func (a *App) Media() *media.Store { return a.mediaStore }

// Mux returns the app's router, for the project's own routes:
//
//	app.Mux().HandleFunc("GET /api/articles/{id}", getArticle)
func (a *App) Mux() *http.ServeMux { return a.mux }

// ReloadSite shows visitors at once what code has changed in the database: a site, a snippet,
// a setting. Without it that takes up to a minute.
func (a *App) ReloadSite() { a.pages.ReloadSites(context.Background()) }

// SetLogger replaces the app's logger. Call it before Setup.
func (a *App) SetLogger(l *slog.Logger) {
	if l != nil {
		a.logger = l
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
