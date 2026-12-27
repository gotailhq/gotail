// Package serve runs the HTTP server of an app.
package serve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"gotail.org/internal/httpstatus"
)

const (
	shutdownTimeout = 10 * time.Second
	maxHeaderBytes  = 128 << 10
)

// Until serves handler on l until ctx ends, and lets the requests finish that are running then.
// What the server itself has to say, such as a panic of a handler, goes to failures unless it is nil.
func Until(ctx context.Context, l net.Listener, handler http.Handler, failures *slog.Logger) error {
	srv := &http.Server{
		Handler:           patient(handler),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    maxHeaderBytes,
		ConnContext:       withConn,
	}
	if failures != nil {
		srv.ErrorLog = slog.NewLogLogger(failures.Handler(), slog.LevelError)
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener{l}) }()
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

// Address is where a browser on this computer finds a server that listens on addr.
func Address(addr string) string {
	host, port, _ := net.SplitHostPort(addr) // the server listens there already
	if net.ParseIP(host).IsUnspecified() {
		host = "" // every network card, and browsers on Windows do not open 0.0.0.0
	}
	return "http://" + net.JoinHostPort(cmp.Or(host, "localhost"), port)
}

// Print writes one line per request to w, without the query string.
func Print(next http.Handler, w io.Writer) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &httpstatus.Recorder{ResponseWriter: rw}
		next.ServeHTTP(rec, r)
		fmt.Fprintf(w, "[%s] %q %d %s\n", start.Format("15:04:05"), r.Method+" "+r.URL.Path, rec.Status(),
			time.Since(start).Round(time.Millisecond))
	})
}
