// Package gotail is the top-level wiring for a GoTail application: one
// Config, one App, and SetupAdmin/SetupSite/Run. Application code registers
// its page types and snippets on the app before calling the setup methods;
// everything else (database, stores, routes) is handled here.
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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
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
	// RevisionMaxPerObject is how many revisions are kept per object (a page or
	// a snippet): the newest ones win and the rest are deleted. Unset (0) uses
	// DefaultRevisionMaxPerObject; a negative value keeps every revision.
	RevisionMaxPerObject int
	// Debug prints a line to stdout for every request: method, path, status and
	// duration.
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
	adminSrv   *admin.Server
	siteH      *site.Handler
	logger     *slog.Logger
	stopAudit  chan struct{} // closes to stop the audit retention job
	// addr is the address Run was told to listen on, used by the startup report
	// to name the public URL.
	addr string
	// fallbacksWired records that the SPA's routes are registered, so SetupNoRoute
	// can be called more than once (Run calls it, and so may an application).
	fallbacksWired atomic.Bool
	// defaultSite caches the default site and its root page (see siteAndRoot),
	// which every URL-producing path needs.
	defaultSite atomic.Pointer[siteRoot]
}

// New opens the database, migrates all core tables, and builds the stores
// from the explicit Config. Register page types and snippets on the app
// before calling SetupAdmin/SetupSite; SetupAdmin migrates registered snippet
// tables alongside the admin setup.
func New(cfg Config) (*App, error) {
	blocks.RegisterAll() // built-in StreamField block types
	if cfg.SiteName == "" {
		cfg.SiteName = "GoTail"
	}
	if cfg.MediaDir == "" {
		cfg.MediaDir = "media"
	}
	if cfg.StaticDir == "" {
		cfg.StaticDir = "static"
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

	db, err := openDB(cfg.DatabaseURL)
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

	sessions := auth.NewStore(0)
	enforcer, err := rbac.NewEnforcer()
	if err != nil {
		return nil, fmt.Errorf("gotail: building enforcer: %w", err)
	}
	pages := page.NewStore(db)
	// Pages know their own public URL (BasePage.GetURL / GetAbsoluteURL). A
	// page read through the store resolves the site root as it is read; a page
	// read with plain GORM falls back to these process-wide defaults.
	pages.SetBaseURL(cfg.BaseURL)
	page.UseDefaultDB(db)
	page.SetDefaultBaseURL(cfg.BaseURL)
	mediaStore := media.NewStore(db, media.NewLocalStorage(cfg.MediaDir))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{i18n.DefaultLocale: {}})

	app := &App{
		cfg:        cfg,
		db:         db,
		mux:        http.NewServeMux(),
		sessions:   sessions,
		enforcer:   enforcer,
		pages:      pages,
		mediaStore: mediaStore,
		catalog:    catalog,
		searchB:    search.NewPortableBackend(db),
		logger:     slog.Default(),
	}
	return app, nil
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

// DB exposes the underlying database (for application migrations and
// programmatic access).
func (a *App) DB() *gorm.DB { return a.db }

// MediaDir exposes the configured media directory (for programmatic media
// stores that must share the app's storage location).
func (a *App) MediaDir() string { return a.cfg.MediaDir }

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
// an application that serves goTail under its own server).
func (a *App) Handler() http.Handler { return a.mux }

// Config returns the configuration the App was built with.
func (a *App) Config() Config { return a.cfg }

// RegisterPageType registers a page type on this app; call it before
// SetupSite, which bootstraps the homepage from the first registered type.
func (a *App) RegisterPageType(p page.PageInterface) { page.RegisterPageType(p) }

// RegisterSnippet registers a snippet type on this app; call it before
// SetupAdmin, which migrates the registered snippet tables. All admin
// presentation metadata (display name, icon, description) comes from the model
// itself via DisplayName() and Meta() (see snippet.SnippetMeta).
func (a *App) RegisterSnippet(s snippet.SnippetInterface) {
	snippet.RegisterSnippet(s)
}

// RegisterSetting registers a singleton setting type on this app; call it
// before SetupAdmin, which migrates the registered setting tables. Each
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

// SetupAdmin migrates registered snippet and setting tables, then mounts the
// admin JSON API at /admin/api/*. The React SPA that consumes it is served for
// every other /admin/* path from the embedded bundle (frontend/dist) by
// App.Run's NoRoute fallback.
func (a *App) SetupAdmin() {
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
	srv := admin.NewServer(a.db, a.sessions, a.enforcer, a.pages, a.mediaStore, a.catalog, a.cfg.SiteName)
	srv.SetLogger(a.logger)
	srv.SetAuditEnabled(!a.cfg.DisableAudit)
	// Resolved here, not raw: the admin trims each object as revisions are
	// recorded, so it needs the default applied too.
	srv.SetRevisionMaxPerObject(a.revisionMaxPerObject())
	srv.Mount(a.mux)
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
	h := site.New(a.db, a.pages, a.mediaStore, a.cfg.StaticDir, a.cfg.BaseURL)
	h.Register(a.mux)
	a.siteH = h

	// Install process-wide fallback resolvers so template rendering
	// ({{.Body.Content}}), which cannot carry a request context, can still
	// resolve media, documents, snippets and pages referenced by blocks.
	streamfield.SetDefaultResolvers(streamfield.DefaultResolvers{
		Media:    a.resolveMedia,
		Document: a.resolveDocument,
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

// resolveDocument resolves a document ID to its public file URL and title.
// Documents live in their own table — the registered document model's — and
// image records are accepted as a fallback for media referenced before the
// Document model landed.
func (a *App) resolveDocument(ctx context.Context, id uint) (string, string, error) {
	if doc, err := a.mediaStore.GetDocument(ctx, id); err == nil {
		return a.mediaStore.FileURL(doc.File), doc.Title, nil
	}
	img, err := a.mediaStore.GetImage(ctx, id)
	if err != nil {
		return "", "", err
	}
	return a.mediaStore.FileURL(img.File), img.Title, nil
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

// ReloadSite drops the cached default site and root page. It is called for you
// when a site changes through page.Store (see Site.SiteVersion); it exists for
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
// load. The cache is keyed by page.Store.SiteVersion, so a site created,
// edited or deleted in the admin is picked up on the next call rather than
// serving stale URLs.
func (a *App) siteAndRoot(ctx context.Context) (*page.Site, *page.BasePage, error) {
	version := a.pages.SiteVersion()
	if v := a.defaultSite.Load(); v != nil && v.version == version {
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
	a.defaultSite.Store(&siteRoot{version: version, site: *site, root: *root})
	return site, root, nil
}

// siteRoot is the cached default site and its root page, tagged with the
// SiteVersion it was read at.
type siteRoot struct {
	version int64
	site    page.Site
	root    page.BasePage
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

// SetupNoRoute wires the fallback route that is not part of the API: the
// embedded React SPA under /admin/, which then routes client-side. The mux
// picks the most specific pattern, so the API and media routes are unaffected by
// the order things are registered in — no fallback juggling needed. It is
// idempotent, since App.Run calls it and an application that serves the handler
// itself may call it too.
func (a *App) SetupNoRoute() {
	if !a.fallbacksWired.CompareAndSwap(false, true) {
		return
	}
	a.mux.HandleFunc("/admin/", serveSPA)
	a.mux.HandleFunc("/admin", serveSPA)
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

// Run starts the HTTP server on addr and blocks until SIGINT/SIGTERM. It says
// where to go (the site, the admin, and the one-time setup link for the first
// admin account when there is none yet), and with Config.Debug set it logs every
// request.
func (a *App) Run(addr string) error {
	a.SetupNoRoute()
	a.StartAuditRetention()
	a.PruneRevisions()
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
	token := randomToken()
	a.adminSrv.SetSetupToken(token)

	return a.publicBase(addr) + "/admin/setup?token=" + token
}

func randomToken() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// Close releases the database connection and stops background jobs.
func (a *App) Close() error {
	if a.stopAudit != nil {
		close(a.stopAudit)
		a.stopAudit = nil
	}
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
