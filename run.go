package gotail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gotail.org/internal/httpstatus"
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
	handler = markPreviews(handler)
	if a.cfg.Debug {
		handler = logRequests(handler, os.Stdout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the program at once
	defer stop()
	return a.serve(ctx, l, handler)
}

// Handler returns the whole app as an http.Handler, for serving it from your own server.
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(a.mux) }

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
		markPreviews(next).ServeHTTP(w, r)
	})
}

const shutdownTimeout = 10 * time.Second

func (a *App) serve(ctx context.Context, l net.Listener, handler http.Handler) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	if a.cfg.Logger != nil {
		srv.ErrorLog = slog.NewLogLogger(a.cfg.Logger.Handler(), slog.LevelError) // such as a panic of a handler
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	fmt.Println("Stopping the server…")
	wait, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if errors.Is(srv.Shutdown(wait), context.DeadlineExceeded) {
		fmt.Printf("Some requests were still running after %s and were cut off.\n", shutdownTimeout)
		return srv.Close()
	}
	return nil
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
	if base := strings.TrimRight(a.cfg.BaseURL, "/"); base != "" {
		return base
	}
	host, port, _ := net.SplitHostPort(addr) // the server listens there already
	if net.ParseIP(host).IsUnspecified() {
		host = "" // every network card, and browsers on Windows do not open 0.0.0.0
	}
	return "http://" + net.JoinHostPort(cmp.Or(host, "localhost"), port)
}

// logRequests prints one line per request to w, without the query string.
func logRequests(h http.Handler, w io.Writer) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &httpstatus.Recorder{ResponseWriter: rw}
		h.ServeHTTP(rec, r)
		fmt.Fprintf(w, "[%s] %q %d %s\n", start.Format("15:04:05"), r.Method+" "+r.URL.Path, rec.Status(),
			time.Since(start).Round(time.Millisecond))
	})
}
