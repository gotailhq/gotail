// Package admin implements the admin interface: a JSON API under /admin/api/*
// consumed by the React SPA (frontend/, compiled to frontend/dist and embedded
// into the binary by the root package). Authentication is session-cookie based
// and enforced on the API routes; the HTML shell of the SPA itself is served
// without auth so client-side routing can show the login screen.
package admin

import (
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/versioning"
)

// Server is the admin application.
type Server struct {
	db  *gorm.DB
	mux *http.ServeMux
	// routes is the mux the route table is being registered on: the server's own
	// while NewServer builds it, the application's while Mount fills it.
	routes     *http.ServeMux
	sessions   *auth.Store
	users      *auth.UserStore
	enforcer   *rbac.Enforcer
	roles      *rbac.Store
	pages      *page.Store
	mediaStore *media.Store
	catalog    *i18n.MessageCatalog
	revisions  *versioning.Store
	audit      *audit.Store
	// search indexes content as it is saved, and answers the admin's search
	// box. It may be nil — a server built without one simply has no search —
	// so every use is guarded.
	search *search.Indexer
	// redirects is the redirects table, managed under Settings. Nil means the
	// project turned redirects off (Config.DisableRedirects): the screens are
	// not offered and the API answers 404.
	redirects *redirect.Store
	// auditOff disables the log entirely: nothing is written, the Settings
	// overview leaves the Audit log section out, and the audit API answers 404.
	// The zero value keeps the log on (see SetAuditEnabled).
	auditOff   bool
	logger     *slog.Logger
	siteName   string
	setupToken string // one-time first-admin setup token; empty disables /admin/setup
	// secureCookies marks the session cookie Secure, for a site served over
	// HTTPS (see SetSecureCookies). It is off by default so that a plain-HTTP
	// development server still signs anyone in.
	secureCookies bool
	// urlBasePath caches the default site's root path, which every page row's
	// public URL is computed against (see Server.urlBase).
	urlBasePath atomic.Pointer[urlBaseEntry]
	// revisionMax caps how many revisions are kept per page or snippet; zero or
	// negative keeps every one (see SetRevisionMaxPerObject).
	revisionMax int
	// maxUploadSize caps the size of an upload request body, in bytes; zero or
	// negative means no cap (see SetMaxUploadSize).
	maxUploadSize int64
	// loginLimits slows repeated failed sign-ins (see api_auth.go). It is built
	// on first use, because the limits can be set after NewServer and before
	// Mount, and lazily because a project that never serves a login should not
	// pay for it.
	loginOnce     sync.Once
	loginLimits   *loginLimiter
	loginMax      int
	loginDisabled bool
}

// NewServer builds the admin server on its own http.ServeMux. The caller is
// responsible for creating the stores (typically via gotail.New). indexer and
// redirects may be nil, in which case the server has no search or no redirects:
// those routes are not registered, and saving content touches no search index.
func NewServer(db *gorm.DB, sessions *auth.Store, enforcer *rbac.Enforcer, pages *page.Store, mediaStore *media.Store, catalog *i18n.MessageCatalog, siteName string, indexer *search.Indexer, redirects *redirect.Store) *Server {
	roleStore := rbac.NewStore(db, enforcer)
	// Groups and their permissions live in the database, so the permission
	// matrix is loaded (and the built-in groups seeded on first run) before any
	// account's role is mirrored into the enforcer.
	if err := roleStore.EnsureStorage(); err != nil {
		panic("gotail: " + err.Error())
	}
	s := &Server{
		db:         db,
		mux:        http.NewServeMux(),
		sessions:   sessions,
		users:      auth.NewUserStore(db),
		enforcer:   enforcer,
		roles:      roleStore,
		pages:      pages,
		mediaStore: mediaStore,
		catalog:    catalog,
		revisions:  versioning.NewStore(db),
		audit:      audit.NewStore(db),
		search:     indexer,
		redirects:  redirects,
		logger:     slog.Default(),
		siteName:   siteName,
		// The media store reads a whole upload into memory, so its ceiling is the
		// real one; matching it here means an upload is refused at the request
		// rather than after being buffered. SetMaxUploadSize overrides both.
		maxUploadSize: mediaStore.MaxUploadSize(),
	}
	// One reader/writer pair serves every content type: the two dispatch on the
	// revision's content type key, which is a page type for pages and
	// "snippet:<table>" for snippets.
	s.revisions.SetLiveReader(s.liveReader)
	s.revisions.SetLiveWriter(s.liveWriter)
	// Roles live on the user rows but are enforced from memory, so re-apply them
	// whenever the server starts.
	s.syncRoles()
	// Hand this enforcer to the permission values, so a project's own code can
	// ask rbac.Perm.Allows(&user) without wiring an enforcer of its own — and
	// gets the same, always-current rules the admin's routes are judged by.
	rbac.SetDefault(s.enforcer)
	s.registerRoutes(s.mux)
	return s
}

// Handler exposes the admin as a plain http.Handler, so a project can mount it
// under its own router (chi, echo, gin, the standard library's mux):
//
//	mux.Handle("/admin/", adminServer.Handler())
func (s *Server) Handler() http.Handler { return s.mux }

// Mux exposes the underlying ServeMux, for code that registers additional
// routes next to the admin's own (gotail.App does).
func (s *Server) Mux() *http.ServeMux { return s.mux }

// SetLogger replaces the logger used for internal failures (an audit write that
// could not be stored, for instance). The app wires its configured logger in;
// without it the server falls back to slog's default.
func (s *Server) SetLogger(l *slog.Logger) {
	if l != nil {
		s.logger = l
	}
}

// logf logs an internal failure. It never fails the request it came from.
func (s *Server) logf(format string, args ...any) {
	if s.logger == nil {
		slog.Error("gotail admin: "+format, args...)
		return
	}
	s.logger.Error("gotail admin: "+format, args...)
}

// AuditStore exposes the audit store (for gotail.App's retention job and for
// tests).
func (s *Server) AuditStore() *audit.Store { return s.audit }

// SetAuditEnabled turns the audit log on or off. It is on by default; a project
// that keeps its own trail calls this with false (gotail.Config.DisableAudit
// does it), and then nothing is recorded, the Settings overview offers no Audit
// log section, and the audit API answers 404. Entries already in the table are
// left alone, so turning it back on shows them again.
//
// The store is kept: the routes are registered either way and check this flag,
// which is why the switch works at any time rather than only before Mount.
func (s *Server) SetAuditEnabled(enabled bool) { s.auditOff = !enabled }

// SetRedirectsEnabled turns the redirects section on or off. It is on by
// default; gotail.Config.DisableRedirects calls this with false, and then the
// Settings overview offers no Redirects section, the redirects API answers 404,
// and the public site does not consult them at all (the app hands it no store).
// Redirects already stored are left alone.
func (s *Server) SetRedirectsEnabled(enabled bool) {
	if !enabled {
		s.redirects = nil
	}
}

// SetRevisionMaxPerObject caps how many revisions are kept per page or snippet:
// the newest ones win, the rest are deleted as each revision is recorded. A zero
// or negative value keeps every revision, so a project that wants the whole
// history sets it that way; gotail.App resolves the default
// (gotail.DefaultRevisionMaxPerObject) before calling this, and prunes whatever
// is already stored once at startup.
func (s *Server) SetRevisionMaxPerObject(max int) { s.revisionMax = max }

// SetMaxUploadSize caps the size of an upload request body, in bytes: the
// media and document upload routes wrap the body in http.MaxBytesReader, so an
// oversized upload is refused before it is read rather than after. A zero or
// negative value removes the cap; the media store has a ceiling of its own
// (media.DefaultMaxUploadSize), and gotail.App keeps the two in step.
func (s *Server) SetMaxUploadSize(n int64) { s.maxUploadSize = n }

// MaxUploadSize is the file ceiling the server was given, so a caller can check
// that it matches the store's.
func (s *Server) MaxUploadSize() int64 { return s.maxUploadSize }

// SetLoginRateLimit sets how many consecutive failed sign-ins an account is
// allowed before it must wait. max at or below zero means Config did not ask for
// a specific number, and the default (LoginRateLimitMax) is used. The limits
// themselves live in login_limit.go.
func (s *Server) SetLoginRateLimit(max int) { s.loginMax = max }

// SetLoginRateLimitEnabled turns failed-sign-in throttling on or off. It is on
// by default; a project that enforces its own, or one whose tests sign in with
// wrong passwords on purpose, calls this with false.
func (s *Server) SetLoginRateLimitEnabled(enabled bool) { s.loginDisabled = !enabled }

// loginLimiter returns the failed-sign-in limiter, or nil when throttling is
// off. Built on first use: the limits can be set after NewServer and before
// Mount, and a project that never serves a login should not pay for it.
func (s *Server) loginLimiter() *loginLimiter {
	if s.loginDisabled {
		return nil
	}
	s.loginOnce.Do(func() { s.loginLimits = newLoginLimiter(s.loginMax) })
	return s.loginLimits
}

// uploadLimit returns the cap to apply to an upload body, or 0 for none. The
// multipart framing (boundaries, the title field) rides in the same body, so a
// little slack is added on top of the file limit: without it a file of exactly
// the limit would be refused over the bytes that describe it.
func (s *Server) uploadLimit() int64 {
	if s.maxUploadSize <= 0 {
		return 0
	}
	const framing = 1 << 20
	return s.maxUploadSize + framing
}

// Mount registers the admin JSON API routes on an external mux (used by
// gotail.App to serve /admin/api/* alongside the public site). The route table
// itself lives in api.go.
func (s *Server) Mount(mux *http.ServeMux) { s.registerRoutes(mux) }

// SetSetupToken enables the first-admin welcome page at /admin/setup with the
// given one-time token. App.Run calls it when no superuser exists yet and
// prints the resulting setup link to stdout.
func (s *Server) SetSetupToken(token string) { s.setupToken = token }

// SetSecureCookies marks the session cookie Secure, so a browser only returns it
// over HTTPS. gotail.New turns it on when Config.BaseURL is an https one: a
// Secure cookie on a plain-HTTP site would never come back, which would look like
// a sign-in that silently does nothing.
func (s *Server) SetSecureCookies(secure bool) { s.secureCookies = secure }
