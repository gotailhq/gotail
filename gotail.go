// Package gotail is the top-level wiring for a GoTail application: one
// Config, one App, and SetupAdmin/SetupSite/Run. Application
// code registers its page types, snippets, and blocks before calling the
// setup methods; everything else (database, stores, routes) is handled here.
package gotail

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotails/admin"
	"github.com/gotailhq/gotails/core/auth"
	"github.com/gotailhq/gotails/core/hooks"
	"github.com/gotailhq/gotails/core/i18n"
	"github.com/gotailhq/gotails/core/media"
	"github.com/gotailhq/gotails/core/page"
	"github.com/gotailhq/gotails/core/rbac"
	"github.com/gotailhq/gotails/core/search"
	"github.com/gotailhq/gotails/core/snippet"
	"github.com/gotailhq/gotails/core/streamfield"
	"github.com/gotailhq/gotails/core/streamfield/blocks"
	"github.com/gotailhq/gotails/core/versioning"
	"github.com/gotailhq/gotails/site"
)

// Config configures a GoTail application.
type Config struct {
	// DatabaseURL is a DSN: "postgres://user:pass@host/db" for PostgreSQL or
	// any SQLite path (":memory:" for an in-memory database; empty defaults
	// to ":memory:").
	DatabaseURL string
	// SiteName is the human-readable site name shown in the admin chrome.
	SiteName string
	// SecretKey is reserved for future signed cookies/tokens; GoTail session
	// tokens are already random.
	SecretKey string
	// MediaDir is the on-disk directory for uploaded files; defaults to
	// "media".
	MediaDir string
	// BaseURL is the public base URL of the site (used in sitemap/robots and
	// media URLs); defaults to "".
	BaseURL string
}

// App is a running GoTail application.
type App struct {
	cfg        Config
	db         *gorm.DB
	engine     *gin.Engine
	sessions   *auth.Store
	enforcer   *rbac.Enforcer
	pages      *page.Store
	mediaStore *media.Store
	catalog    *i18n.MessageCatalog
	searchB    search.SearchBackend
	adminSrv   *admin.Server
	siteH      *site.Handler
}

// New opens the database, migrates all core tables (plus any snippet models
// already registered), and builds the stores. Register page types and
// snippets before calling SetupAdmin/SetupSite.
func New(cfg Config) (*App, error) {
	blocks.RegisterAll() // built-in StreamField block types
	if cfg.SiteName == "" {
		cfg.SiteName = "GoTail"
	}
	if cfg.MediaDir == "" {
		cfg.MediaDir = "media"
	}

	db, err := openDB(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("gotail: opening database: %w", err)
	}

	// Core tables.
	coreModels := []any{
		&page.BasePage{},
		&page.Site{},
		&media.Image{},
		&media.Rendition{},
		&auth.User{},
		&versioning.Revision{},
		&search.ContentIndex{},
	}
	for _, m := range coreModels {
		if err := db.AutoMigrate(m); err != nil {
			return nil, fmt.Errorf("gotail: migrating %T: %w", m, err)
		}
	}
	// Snippet tables (registered before New).
	for _, reg := range snippet.AllSnippets() {
		if err := db.AutoMigrate(reg.Proto); err != nil {
			return nil, fmt.Errorf("gotail: migrating snippet %q: %w", reg.Proto.TableName(), err)
		}
	}

	sessions := auth.NewStore(0)
	enforcer, err := rbac.NewEnforcer()
	if err != nil {
		return nil, fmt.Errorf("gotail: building enforcer: %w", err)
	}
	pages := page.NewStore(db)
	mediaStore := media.NewStore(db, media.NewLocalStorage(cfg.MediaDir))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{i18n.DefaultLocale: {}})

	gin.SetMode(gin.ReleaseMode) // before engine creation to avoid debug-mode warning
	app := &App{
		cfg:        cfg,
		db:         db,
		engine:     gin.New(),
		sessions:   sessions,
		enforcer:   enforcer,
		pages:      pages,
		mediaStore: mediaStore,
		catalog:    catalog,
		searchB:    search.NewPortableBackend(db),
	}
	return app, nil
}

// DB exposes the underlying database (for application migrations and
// programmatic access).
func (a *App) DB() *gorm.DB { return a.db }

// MediaDir exposes the configured media directory (for programmatic media
// stores that must share the app's storage location).
func (a *App) MediaDir() string { return a.cfg.MediaDir }

// Engine exposes the Gin engine after setup (mainly for tests).
func (a *App) Engine() *gin.Engine { return a.engine }

// SetupAdmin mounts the admin JSON API at /admin/api/*. The React SPA that
// consumes it is served for every other /admin/* path from the embedded
// bundle (frontend/dist) by App.Run's NoRoute fallback.
func (a *App) SetupAdmin() {
	srv := admin.NewServer(a.db, a.sessions, a.enforcer, a.pages, a.mediaStore, a.catalog, a.cfg.SiteName)
	srv.Mount(a.engine)
	a.adminSrv = srv
}

// SetupSite mounts the public site at /* (including media and sitemap). It
// migrates the page extras tables, then prepares the tree: an abstract root,
// a default homepage child when the tree is empty, and a default site
// pointing at the homepage.
func (a *App) SetupSite() {
	if err := page.MigrateExtras(a.db); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}
	if err := a.ensureRootAndSite(); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}
	h := site.New(a.db, a.pages, a.mediaStore, a.cfg.BaseURL)
	h.Register(a.engine)
	a.siteH = h

	// Install process-wide fallback resolvers so template rendering
	// ({{.Body.Content}}), which cannot carry a request context, can still
	// resolve media, documents, snippets and pages referenced by blocks.
	streamfield.SetDefaultResolvers(streamfield.DefaultResolvers{
		Media:    a.resolveMedia,
		Document: a.resolveDocument, // documents are stored as media records
		Snippet:  a.renderSnippet,
		Page:     a.resolvePageURL,
	})
}

// resolveMedia resolves an image ID to its public file URL and the alt text
// stored on the record.
func (a *App) resolveMedia(ctx context.Context, id uint) (string, string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", "", err
	}
	return a.mediaStore.FileURL(img.File), img.AltText, nil
}

// resolveDocument resolves a document ID to its public file URL.
func (a *App) resolveDocument(ctx context.Context, id uint) (string, error) {
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", err
	}
	return a.mediaStore.FileURL(img.File), nil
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

// resolvePageURL resolves a page ID to its public URL path (relative to the
// default site's root).
func (a *App) resolvePageURL(ctx context.Context, id uint) (string, error) {
	base, err := a.pages.GetPage(ctx, id)
	if err != nil || !base.Live {
		return "", fmt.Errorf("page %d is not live", id)
	}
	site, err := a.pages.FindDefaultSite(ctx)
	if err != nil {
		return "", err
	}
	root, err := a.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		return "", err
	}
	return page.RelativeURL(root.Path, base.Path), nil
}

// ensureRootAndSite prepares the tree for serving: it registers the abstract
// root type, migrates legacy trees to the abstract-root layout, ensures the
// abstract root and (when no top-level page exists yet) a published homepage
// of the first registered app page type, and creates the default site
// pointing at that homepage when no site exists yet.
func (a *App) ensureRootAndSite() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	page.RegisterPageType(&page.RootPage{})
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
		homeType := ""
		for _, t := range page.PageTypesInRegistrationOrder() {
			if t != page.RootPageContentType {
				homeType = t
				break
			}
		}
		if homeType == "" {
			return errors.New("no page types registered; register at least one before SetupSite")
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
	return a.pages.EnsureDefaultSite(ctx, hostFromBaseURL(a.cfg.BaseURL), homeID)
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

// SetupNoRoute wires the final fallback for unmatched routes: /admin/* is
// served by the embedded React SPA (client-side routing), and everything else
// falls through to public page serving. It must run after SetupSite so it
// overrides the site's own NoRoute handler; App.Run calls it automatically.
func (a *App) SetupNoRoute() {
	a.engine.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if p == "/admin" || strings.HasPrefix(p, "/admin/") {
			serveSPA(c)
			return
		}
		if a.siteH != nil {
			a.siteH.ServePage(c)
			return
		}
		c.Status(http.StatusNotFound)
	})
}

// Run starts the HTTP server on addr and blocks until SIGINT/SIGTERM.
func (a *App) Run(addr string) error {
	a.SetupNoRoute()
	srv := &http.Server{Addr: addr, Handler: a.engine}

	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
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

// Close releases the database connection.
func (a *App) Close() error {
	sqlDB, err := a.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// openDB opens the configured database. SQLite is the portable default;
// postgres:// DSNs use the PostgreSQL driver (runtime only — all tests run
// on SQLite).
func openDB(url string) (*gorm.DB, error) {
	if url == "" || !strings.HasPrefix(url, "postgres") {
		if url == "" {
			url = ":memory:"
		}
		return gorm.Open(sqlite.Open(url), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
	}
	return gorm.Open(postgres.Open(url), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

// Re-exports for application-level hook registration.
var (
	RegisterHook    = hooks.RegisterHook
	ExecuteHooks    = hooks.ExecuteHooks
	RegisteredCount = hooks.RegisteredCount
)

type HookType = hooks.HookType
