// Package serve runs the HTTP server of an app.
package serve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const (
	shutdownTimeout = 10 * time.Second
	maxHeaderBytes  = 128 << 10
)

// Until serves handler on l until ctx ends, and lets the requests finish that are running then.
// What the server itself has to say, such as a panic of a handler, goes to failures unless it is nil. say prints
// why it does not end at once.
func Until(ctx context.Context, l net.Listener, handler http.Handler, failures *slog.Logger, say func(string)) error {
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
	wait, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	defer time.AfterFunc(time.Second, func() { say("Waiting for requests that are still running…") }).Stop()
	if errors.Is(srv.Shutdown(wait), context.DeadlineExceeded) {
		say(fmt.Sprintf("They were cut off after %s.", shutdownTimeout))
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
