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
	"gotail.org/core/redirect"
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
		formfield.CheckFields(reflect.Indirect(reflect.ValueOf(own)).Type())
	}

	logs.UseDefault(cmp.Or(cfg.Logger, logForPeople()))
	ownsDB := cfg.DB == nil
	if cfg.DB, err = cfg.database(); err != nil {
		return nil, fmt.Errorf("gotail: opening database: %w", err)
	}
	useWAL(cfg.DB)
	keepConnections(cfg.DB)
	cleancommit.Use(cfg.DB)
	if err := errors.Join(page.ReadTypes(cfg.DB), together.Use(cfg.DB, tables.Of)); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}
	// PostgreSQL refuses a prepared SELECT * once a newer server has added a column.
	db := cfg.DB.Session(&gorm.Session{QueryFields: true})
	db.DisableNestedTransaction = false // what fails in the middle of something has to leave no traces

	if err := migrate.OneAtATime(db, func() error { return migrate.AllOrNothing(db, tables.Migrate) }); err != nil {
		return nil, fmt.Errorf("gotail: %w", err)
	}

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
	mediaStore := media.NewStore(db, storage)
	mediaStore.SetMaxUploadSize(cfg.MaxUploadSize)
	media.UseDefaultStore(mediaStore)

	searchBackend := cfg.Search
	if searchBackend == nil {
		searchBackend = search.NewSimpleBackend(db)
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
		search:     search.NewIndexer(pages, searchBackend),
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
	app.open, app.close = context.WithCancel(context.Background())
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

// Pages creates, changes and publishes pages from your own code, as the admin does.
func (a *App) Pages() *page.Store { return a.pages }

// Media is the library of images and documents.
func (a *App) Media() *media.Store { return a.mediaStore }

// Search finds content, for a search page of your own. Everything saved in the admin is indexed already, and
// every page, image and document that your own code stores or deletes; index what else it saves with its Index.
func (a *App) Search() *search.Indexer { return a.search }

// Mux returns the app's router, for the project's own routes:
//
//	app.Mux().HandleFunc("GET /api/articles/{id}", getArticle)
func (a *App) Mux() *http.ServeMux { return a.mux }

// Redirects returns the redirect store, or nil when Config.DisableRedirects is set.
func (a *App) Redirects() *redirect.Store {
	if a.cfg.DisableRedirects {
		return nil
	}
	return redirect.NewStore(a.db)
}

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

// HasPublicSite reports whether a page type has a template, so that Setup mounted the site.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

// ReloadSite shows visitors at once what code has changed in the database: a site, a snippet,
// a setting. Without it that takes up to a minute.
func (a *App) ReloadSite() { a.pages.ReloadSites(context.Background()) }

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
