// Package admin is the JSON API behind the admin's React app. Every route except sign-in
// and first-admin setup requires a session.
package admin

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/ratelimit"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/redirect"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/versioning"
)

// Server is the admin application.
type Server struct {
	db  *gorm.DB
	mux *http.ServeMux
	// routes is the mux being filled: the server's own, or the application's in Mount.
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
	// search may be nil, which means there is no search.
	search *search.Indexer
	// redirects is nil when the project turned redirects off.
	redirects *redirect.Store
	// auditOff turns the audit log off; the zero value keeps it on.
	auditOff   bool
	logger     *slog.Logger
	siteName   string
	setupMu    sync.Mutex // held while a superuser is created, so that the token works once
	setupToken string     // one-time first-admin setup token; empty disables /admin/setup
	// secureCookies marks the session cookie Secure, for a site served over HTTPS.
	secureCookies bool
	// revisionMax is the most revisions kept per object; zero or negative keeps them all.
	revisionMax int
	// maxUploadSize is in bytes; zero or negative means no limit.
	maxUploadSize int64
	// loginLimits is built on first use, because the limit can be set after NewServer.
	loginOnce     sync.Once
	loginLimits   *ratelimit.Limiter
	loginMax      int
	loginDisabled bool
}

// NewServer builds the admin server on its own http.ServeMux. A nil indexer means no
// search and nil redirects means no redirects: their routes are not registered.
func NewServer(db *gorm.DB, sessions *auth.Store, enforcer *rbac.Enforcer, pages *page.Store, mediaStore *media.Store, catalog *i18n.MessageCatalog, siteName string, indexer *search.Indexer, redirects *redirect.Store) *Server {
	roleStore := rbac.NewStore(db, enforcer)
	if err := roleStore.EnsureStorage(); err != nil {
		panic("gotail: " + err.Error())
	}
	s := &Server{
		db:            db,
		mux:           http.NewServeMux(),
		sessions:      sessions,
		users:         auth.NewUserStore(db),
		enforcer:      enforcer,
		roles:         roleStore,
		pages:         pages,
		mediaStore:    mediaStore,
		catalog:       catalog,
		revisions:     versioning.NewStore(db),
		audit:         audit.NewStore(db),
		search:        indexer,
		redirects:     redirects,
		logger:        slog.Default(),
		siteName:      siteName,
		maxUploadSize: mediaStore.MaxUploadSize(),
	}
	s.revisions.SetLiveReader(s.liveReader)
	s.revisions.SetLiveWriter(s.liveWriter)
	// Lets a project's own code call rbac.Perm.Allows with these rules.
	rbac.SetDefault(s.enforcer)
	s.registerRoutes(s.mux)
	return s
}

// Handler exposes the JSON API as an http.Handler, to mount under a project's own router:
//
//	mux.Handle("/admin/api/", adminServer.Handler())
func (s *Server) Handler() http.Handler { return s.mux }

// Mux exposes the underlying ServeMux, for routes registered next to the admin's own.
func (s *Server) Mux() *http.ServeMux { return s.mux }

// SetLogger replaces the logger used for internal failures.
func (s *Server) SetLogger(l *slog.Logger) {
	if l != nil {
		s.logger = l
	}
}

func (s *Server) logf(format string, args ...any) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("gotail admin: " + fmt.Sprintf(format, args...))
}

// AuditStore exposes the audit store.
func (s *Server) AuditStore() *audit.Store { return s.audit }

// SetAuditEnabled turns the audit log on or off. It is on by default. While it is off
// nothing is recorded and the audit API answers 404; stored entries are kept.
func (s *Server) SetAuditEnabled(enabled bool) { s.auditOff = !enabled }

// SetRedirectsEnabled turns the redirects section off when given false. Call it before
// Mount. Stored redirects are kept.
func (s *Server) SetRedirectsEnabled(enabled bool) {
	if !enabled {
		s.redirects = nil
	}
}

// SetRevisionMaxPerObject limits how many revisions are kept per object; zero or negative
// keeps them all. Only snippets are trimmed as revisions are recorded.
func (s *Server) SetRevisionMaxPerObject(max int) { s.revisionMax = max }

// SetMaxUploadSize limits an upload, in bytes; zero or negative removes the limit. The
// media store has a limit of its own.
func (s *Server) SetMaxUploadSize(n int64) { s.maxUploadSize = n }

// MaxUploadSize returns the upload limit in bytes.
func (s *Server) MaxUploadSize() int64 { return s.maxUploadSize }

// SetLoginRateLimit sets how many failed sign-ins in a row an account is allowed before
// it must wait. Zero or less means LoginRateLimitMax.
func (s *Server) SetLoginRateLimit(max int) { s.loginMax = max }

// SetLoginRateLimitEnabled turns the failed sign-in limit on or off. It is on by default.
func (s *Server) SetLoginRateLimitEnabled(enabled bool) { s.loginDisabled = !enabled }

// loginLimiter returns the limiter for failed sign-ins, or nil when it is off.
func (s *Server) loginLimiter() *ratelimit.Limiter {
	if s.loginDisabled {
		return nil
	}
	s.loginOnce.Do(func() {
		if s.loginMax <= 0 {
			s.loginMax = LoginRateLimitMax
		}
		s.loginLimits = ratelimit.New(s.loginMax, loginWait, loginQuietWindow)
	})
	return s.loginLimits
}

// uploadLimit is the limit for an upload body, or 0 for none. The extra room is for the
// multipart framing: without it a file of exactly the limit would be refused.
func (s *Server) uploadLimit() int64 {
	if s.maxUploadSize <= 0 {
		return 0
	}
	const framing = 1 << 20
	return s.maxUploadSize + framing
}

// Mount registers the admin JSON API routes on an external mux.
func (s *Server) Mount(mux *http.ServeMux) { s.registerRoutes(mux) }

// SetSetupToken enables /admin/setup with a one-time token; an empty one disables it.
func (s *Server) SetSetupToken(token string) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	s.setupToken = token
}

// SetSecureCookies marks the session cookie Secure. Leave it off on plain HTTP, where the
// browser would not send the cookie back and signing in would silently fail.
func (s *Server) SetSecureCookies(secure bool) { s.secureCookies = secure }
