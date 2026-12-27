package serve

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// start serves handler on a free port. stopped gets the result of Until.
func start(t *testing.T, handler http.HandlerFunc, failures *slog.Logger) (url string, stop func(), stopped chan error) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stopped = make(chan error, 1)
	go func() { stopped <- Until(ctx, l, handler, failures) }()
	return "http://" + l.Addr().String(), stop, stopped
}

func TestStoppingWaitsForRunningRequests(t *testing.T) {
	started, finish, answer := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	url, stop, stopped := start(t, func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-finish
		_, _ = io.WriteString(w, "done")
	}, nil)
	go func() {
		res, err := http.Get(url)
		if err != nil {
			answer <- err.Error()
			return
		}
		body, _ := io.ReadAll(res.Body)
		answer <- string(body)
	}()

	<-started
	stop()
	select {
	case err := <-stopped:
		t.Fatalf("the server stopped during a request: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	if got := <-answer; got != "done" {
		t.Errorf("the running request got %q", got)
	}
	if err := <-stopped; err != nil {
		t.Errorf("stopping reported %v", err)
	}
}

func TestAPanicIsLogged(t *testing.T) {
	var logged bytes.Buffer
	url, stop, stopped := start(t, func(http.ResponseWriter, *http.Request) { panic("a handler has failed") }, slog.New(slog.NewTextHandler(&logged, nil)))
	if res, err := http.Get(url); err == nil {
		res.Body.Close()
		t.Errorf("a handler that panics answers %s", res.Status)
	}
	stop()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "a handler has failed") {
		t.Errorf("the logger does not hear of a panic: %q", &logged)
	}
}

// Print is there with Config.Debug.
func TestPrintHidesNothingFromAHandler(t *testing.T) {
	read := make(chan struct{})
	url, stop, _ := start(t, Print(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/socket" {
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 6\r\n\r\nsocket")
			return
		}
		_, _ = io.WriteString(w, "stream")
		w.(http.Flusher).Flush()
		<-read
	}), io.Discard).ServeHTTP, nil)
	defer stop()
	for _, want := range []string{"stream", "socket"} {
		res, err := http.Get(url + "/" + want)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 6)
		if _, err := io.ReadFull(res.Body, got); err != nil || string(got) != want {
			t.Errorf("/%s sends %q, %v", want, got, err)
		}
		if want == "stream" {
			close(read) // not before the first words have arrived
		}
		res.Body.Close()
	}
}

func TestTheAddressOpensInABrowser(t *testing.T) {
	for addr, want := range map[string]string{
		"localhost:8080":    "http://localhost:8080",
		"192.168.1.20:8080": "http://192.168.1.20:8080",
		"[::1]:8080":        "http://[::1]:8080",
		// Every network card.
		":8080":        "http://localhost:8080",
		"0.0.0.0:8080": "http://localhost:8080",
		"[::]:8080":    "http://localhost:8080",
	} {
		if got := Address(addr); got != want {
			t.Errorf("a server at %s is found at %s, want %s", addr, got, want)
		}
	}
}
