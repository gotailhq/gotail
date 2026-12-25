package gotail

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/versioning"
	"gotail.org/internal/serve"
	"gotail.org/internal/site"
)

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
	handler = site.MarkPreviews(handler)
	if a.cfg.Debug {
		handler = serve.Print(handler, os.Stdout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the program at once
	defer stop()
	return serve.Until(ctx, l, handler, a.cfg.Logger)
}

// Handler returns the whole app as an http.Handler, for serving it from your own server.
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(site.MarkPreviews(a.mux)) }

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
		next.ServeHTTP(w, r)
	})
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
	return cmp.Or(strings.TrimRight(a.cfg.BaseURL, "/"), serve.Address(addr))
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
	token := rand.Text() // whoever has it becomes a superuser
	a.adminSrv.SetSetupToken(token)

	return a.publicBase(addr) + "/admin/setup?token=" + token
}

// StartAuditRetention deletes audit entries older than the retention window, at once and
// then daily until Close. Run calls it; an app that serves Handler itself must do so too.
func (a *App) StartAuditRetention() {
	days := a.cfg.AuditRetentionDays
	if days < 0 || a.cfg.DisableAudit {
		return // keeping everything, or nothing to keep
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

	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-a.open.Done():
				return
			case <-ticker.C:
				purge()
			}
		}
	}()
}

// PruneRevisions trims each page's and snippet's history to Config.RevisionMaxPerObject,
// keeping the newest. Run calls it at startup.
func (a *App) PruneRevisions() {
	maxPerObject := a.cfg.RevisionMaxPerObject
	if maxPerObject < 0 {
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
	n, err := a.sessions.PruneExpired()
	if err != nil {
		a.logger.Error("gotail: pruning sessions", "error", err)
		return
	}
	if n > 0 {
		a.logger.Info("gotail: pruned expired sessions", "sessions", n)
	}
}
