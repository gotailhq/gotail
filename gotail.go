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
	"os"
	"reflect"
	"strings"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/admin"
	"gotail.org/internal/away"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/formfield"
	"gotail.org/internal/logs"
	"gotail.org/internal/migrate"
	"gotail.org/internal/references"
	"gotail.org/internal/registered"
	"gotail.org/internal/spa"
	"gotail.org/internal/tables"
	"gotail.org/internal/terminal"
	"gotail.org/internal/together"
	"gotail.org/internal/trash"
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
	references *references.Book
	appCache   cache.Cache
	react      *spa.App
	adminSrv   *admin.Server
	extRoutes  []extRoute // registered before Setup
	logger     *slog.Logger
	previewAt  *url.URL // Config.PreviewURL, or nil
	ownsDB     bool
	open       context.Context // until Close
	close      context.CancelFunc
	stopJobs   func() // ends what StartJobs has started
	setupDone  atomic.Bool
	publicSite atomic.Bool
	beFirst    func(ctx context.Context) // visits new pages, if there is a public site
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
	baseURL := cfg.BaseURL
	if err := cfg.checkBaseURL(); err != nil {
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
	cfg.TrashRetentionDays = cmp.Or(cfg.TrashRetentionDays, DefaultTrashRetentionDays)
	cfg.RevisionMaxPerObject = cmp.Or(cfg.RevisionMaxPerObject, DefaultRevisionMaxPerObject)
	if cfg.RevisionMaxPerObject == 1 {
		cfg.RevisionMaxPerObject = 2 // or discarding a draft would push it out of the history
	}
	// These models name their tables, so they are set before anything is migrated.
	auth.RegisterUserModel(cfg.AuthUserModel)
	media.RegisterImageModel(cfg.ImageModel)
	media.RegisterDocumentModel(cfg.DocumentModel)
	for _, own := range []any{auth.UserPrototype(), media.ImagePrototype(), media.DocumentPrototype()} {
		t := reflect.Indirect(reflect.ValueOf(own)).Type()
		formfield.CheckFields(t)
		formfield.HideKeys(t)
	}

	logs.UseDefault(cmp.Or(cfg.Logger, logForPeople()))
	ownsDB := cfg.DB == nil
	if cfg.DB, err = cfg.database(); err != nil {
		return nil, fmt.Errorf("gotail: opening database: %w", err)
	}
	useWAL(cfg.DB)
	keepConnections(cfg.DB)
	cleancommit.Use(cfg.DB)
	if err := errors.Join(page.ReadTypes(cfg.DB), together.Use(cfg.DB, references.TargetOf)); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	// Both are for the handle of the project as well, or that would do something else than app.DB().
	cfg.DB.QueryFields = true               // PostgreSQL refuses a prepared SELECT * once a newer server has added a column
	cfg.DB.DisableNestedTransaction = false // what fails in the middle of something has to leave no traces
	db := cfg.DB.Session(&gorm.Session{})

	if err := migrate.OneAtATime(db, func() error { return migrate.AllOrNothing(db, tables.Migrate) }); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}

	own := cleancommit.WithoutPrepared(db)
	sessions := auth.NewStore(db, cfg.SecretKey, 0)
	appCache := cfg.Cache
	if appCache == nil {
		appCache = cache.NewMemory()
	} else {
		appCache = away.Watch(appCache)
	}
	// These defaults are process-wide, as is that of logs.
	trash.UseDefault(!cfg.DisableTrash)
	pages := page.NewStore(db).UseCache(appCache)
	pages.SetBaseURL(cfg.BaseURL)
	page.UseDefaultStore(pages)
	snippet.UseDefaultDB(db)
	page.UseDefaultCache(appCache)
	rbac.UseDefaultCache(appCache)
	auth.UseDefaultStore(sessions)
	richtext.UseDefaultBackend(cfg.RichText)
	storage := cfg.Storage
	if storage == nil {
		storage = media.NewLocalBackend(cfg.MediaDir)
	}
	mediaStore := media.NewStore(own, storage)
	mediaStore.SetMaxUploadSize(cfg.MaxUploadSize)
	media.UseDefaultStore(mediaStore)

	indexed := pages
	if own != db {
		indexed = page.NewStore(own).UseCache(appCache)
	}
	searchBackend := cfg.Search
	if searchBackend == nil {
		searchBackend = search.NewSimpleBackend(own)
	}

	react := spa.New(spa.Brand{Site: cfg.SiteName, Name: cfg.AdminName, Logo: cfg.AdminLogo}, cfg.Debug)
	if cfg.RichText != nil {
		script, style := cfg.RichText.Editor()
		react.AddScript("rich-text.js", script)
		react.AddStyle("rich-text.css", style)
	}
	react.AddURLs(cfg.AdminScripts, cfg.AdminStyles)
	react.Images = []string{mediaStore.FileURL("image"), cfg.AdminLogo}

	app := &App{
		cfg:        cfg,
		ownsDB:     ownsDB,
		db:         db,
		mux:        http.NewServeMux(),
		sessions:   sessions,
		enforcer:   rbac.NewEnforcer(),
		pages:      pages,
		mediaStore: mediaStore,
		search:     search.NewIndexer(indexed, searchBackend),
		appCache:   appCache,
		react:      react,
		previewAt:  previewAt,
		logger:     cfg.Logger,
	}
	if app.logger == nil && cfg.Debug {
		app.logger = logs.Default()
	} else if app.logger == nil {
		app.logger = logs.WarningsOnly(logs.Default())
	}
	app.search.Use(db)
	app.open, app.close = context.WithCancel(context.Background())
	if err := registered.Use(own, app.rowsChanged); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	if app.references, err = references.Use(own); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	app.stopJobs = func() {}
	react.Frames = app.previewOrigins
	app.warnSecretKey(cfg.SecretKey)
	if cfg.BaseURL != baseURL {
		app.logger.Warn("gotail: Config.BaseURL has a path, which is left out: a site is always at the top of its host", "BaseURL", baseURL, "used", cfg.BaseURL)
	}
	running.Store(app)
	return app, nil
}

// useWAL sets a new SQLite file to a mode in which saving takes half the time, and nobody waits while somebody else saves. SQLite
// remembers it. A file that has something in it already stays as it is, because it may have backups that know of no -wal file.
func useWAL(db *gorm.DB) {
	if db.Dialector.Name() != "sqlite" {
		return
	}
	if at := reflect.Indirect(reflect.ValueOf(db.Dialector)).FieldByName("DSN"); at.IsValid() && strings.Contains(at.String(), "journal") {
		return // the project has chosen a mode
	}
	quiet := db.Session(&gorm.Session{Logger: logger.Discard}) // not every disk can do it, and everything works without it
	var tables int64
	if err := quiet.Raw("SELECT COUNT(*) FROM sqlite_master").Scan(&tables).Error; err == nil && tables == 0 {
		quiet.Exec("PRAGMA journal_mode = WAL")
	}
}

// keepConnections lets ten connections wait for the next visitors. Go keeps two of them, so with more visitors at once it closes and opens
// them all the time, and to open one takes longer than to read a page. A number that the project has set itself stays.
func keepConnections(db *gorm.DB) {
	pool, err := db.DB()
	if err != nil {
		return
	}
	if set := reflect.ValueOf(pool).Elem().FieldByName("maxIdleCount"); set.IsValid() && set.CanInt() && set.Int() == 0 { // nobody else tells
		pool.SetMaxIdleConns(10)
	}
}

// logForPeople is easy to read, for a program that somebody looks at and that has chosen no other log. Else it is nil.
func logForPeople() *slog.Logger {
	out := terminal.To(os.Stderr)
	if !out.IsTerminal || fmt.Sprintf("%T", slog.Default().Handler()) != "*slog.defaultHandler" {
		return nil
	}
	return slog.New(out.Log())
}

// rowsChanged hears of the snippets and settings that somebody has stored or deleted, in the admin or in the code of the project.
func (a *App) rowsChanged(ctx context.Context, table string, ids []uint) {
	if a.open.Err() != nil {
		return
	}
	a.pages.ReloadSites(ctx)
	if err := a.search.RowsChanged(ctx, table, ids); err != nil {
		a.logger.Error("gotail: indexing for the search", "table", table, "error", err)
	}
}

// Close stops background jobs and closes the database, unless the project passed it in.
func (a *App) Close() error {
	a.stopJobs()
	a.mediaStore.Wait()
	a.close()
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

// Mux returns the app's router, for the project's own routes:
//
//	app.Mux().HandleFunc("GET /api/articles/{id}", getArticle)
func (a *App) Mux() *http.ServeMux { return a.mux }

// HasPublicSite reports whether a page type has a template, so that Setup mounted the site.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

// ReloadSite shows visitors at once what you have changed in a table of your own that isn't registered, or with SQL of your own. Without it
// that takes up to a minute. For pages, snippets, settings and the library GoTail does it itself.
func (a *App) ReloadSite() { a.pages.ReloadSites(context.Background()) }
