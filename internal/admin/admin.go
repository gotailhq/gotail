// Package admin is the JSON API behind the admin's React app. Every route except sign-in
// and first-admin setup requires a session.
package admin

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/ratelimit"
	"gotail.org/core/rbac"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/versioning"
	"gotail.org/internal/trash"
	"gotail.org/internal/update"
)

// Options is what the admin works with. It must not change while the server runs.
type Options struct {
	Mux       *http.ServeMux // gets the routes; nil means one of its own
	DB        *gorm.DB
	Sessions  *auth.Store
	Enforcer  *rbac.Enforcer
	Pages     *page.Store
	Media     *media.Store    // its upload limit is that of the admin
	Search    *search.Indexer // nil means no search
	Redirects *redirect.Store // nil means no redirects
	Logger    *slog.Logger    // nil means slog.Default
	SiteName  string
	Version   string        // of GoTail, or "" when it is not known
	Updates   *update.Check // nil means that nobody looks for a newer GoTail
	// PreviewURL is where a front end of the project shows a page without a template while it
	// is edited. It is nil without such a front end.
	PreviewURL func(p *page.BasePage) *url.URL
	// SecureCookies marks the session cookie Secure. Leave it off on plain HTTP, where the
	// browser would not send the cookie back and signing in would silently fail.
	SecureCookies bool
	// DisableAudit records nothing, and the audit API answers 404. Stored entries are kept.
	DisableAudit bool
	// TrashDays is how long something stays in the trash; negative is until somebody empties it.
	TrashDays int
	// RevisionMax is how many revisions are kept per object; zero or negative keeps them all.
	RevisionMax int
	// LoginRateLimitMax is how many failed sign-ins in a row an account is allowed before it
	// must wait. Zero or less means the default, and DisableLoginRateLimit turns the wait off.
	LoginRateLimitMax     int
	DisableLoginRateLimit bool
}

// Server is the admin application.
type Server struct {
	Options
	users       *auth.UserStore
	roles       *rbac.Store
	revisions   *versioning.Store
	audit       *audit.Store
	hasTrash    bool
	loginLimits *ratelimit.Limiter
	setupMu     sync.Mutex                // held while a superuser is created, so that the token works once
	setupToken  string                    // one-time first-admin setup token; empty disables /admin/setup
	jobs        atomic.Pointer[time.Time] // see JobsRunSince
	Publishing  sync.WaitGroup            // of PublishDue, which goes on while a signal takes long
}

// NewServer builds the admin and the tables of its groups. It panics when the database refuses them.
func NewServer(o Options) *Server {
	roles := rbac.NewStore(o.DB, o.Enforcer)
	if err := roles.EnsureStorage(page.AnyPageType()); err != nil {
		panic("gotail: " + err.Error())
	}
	if o.Mux == nil {
		o.Mux = http.NewServeMux()
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.LoginRateLimitMax <= 0 {
		o.LoginRateLimitMax = LoginRateLimitMax
	}
	s := &Server{
		Options:     o,
		users:       auth.NewUserStore(o.DB),
		roles:       roles,
		revisions:   versioning.NewStore(o.DB),
		audit:       audit.NewStore(o.DB),
		hasTrash:    trash.On(),
		loginLimits: ratelimit.New(o.LoginRateLimitMax, loginWait, loginQuietWindow),
	}
	// Lets a project's own code call rbac.Perm.Allows with these rules.
	rbac.SetDefault(o.Enforcer)
	s.registerRoutes()
	return s
}

// Handler answers everything below /admin/api/.
func (s *Server) Handler() http.Handler { return s.Mux }

func (s *Server) logf(format string, args ...any) {
	s.Logger.Error("gotail admin: " + fmt.Sprintf(format, args...))
}

// SetSetupToken enables /admin/setup with a one-time token; an empty one disables it.
func (s *Server) SetSetupToken(token string) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	s.setupToken = token
}
