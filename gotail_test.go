package gotail

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"gotail.org/internal/testutil"
)

func TestStoppingWaitsForRunningRequests(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, finish := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-finish
		_, _ = io.WriteString(w, "done")
	})
	ctx, stop := context.WithCancel(context.Background())
	stopped, answer := make(chan error, 1), make(chan string, 1)
	go func() { stopped <- (&App{}).serve(ctx, l, handler) }()
	go func() {
		res, err := http.Get("http://" + l.Addr().String())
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

func TestTheServerHasTheLoggerOfTheApp(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	var logged bytes.Buffer
	app := &App{cfg: Config{Logger: slog.New(slog.NewTextHandler(&logged, nil))}}
	stopped := make(chan error, 1)
	go func() {
		stopped <- app.serve(ctx, l, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("a handler has failed") }))
	}()
	if res, err := http.Get("http://" + l.Addr().String()); err == nil {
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

func TestOwnTablesAreComplete(t *testing.T) {
	db := testutil.NewTestDB(t)
	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	app.Setup()
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	tables = slices.DeleteFunc(tables, func(name string) bool { return strings.HasPrefix(name, "sqlite_") })
	slices.Sort(tables)
	own := ownTables()
	slices.Sort(own)
	if !slices.Equal(tables, own) {
		t.Errorf("the database has %v\nand ownTables says %v", tables, own)
	}
	for _, name := range own {
		if !strings.HasPrefix(name, "gotail_") {
			t.Errorf("another program may have a table %s in the same database", name)
		}
		indexes, err := db.Migrator().GetIndexes(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, index := range indexes {
			if !strings.Contains(index.Name(), "gotail_") {
				t.Errorf("another program may have an index %s in the same database", index.Name())
			}
		}
	}
}

func TestScriptsGoBeforeTheBundleAndStylesAfterIt(t *testing.T) {
	x := newAdminExtras(false)
	x.registerStyle("pink.css", []byte(":root { --accent: pink }"))
	got := string(x.inject([]byte(`<head><link rel="modulepreload" href="/admin/assets/index.js">` +
		`<script type="module" src="/admin/assets/index.js"></script><link rel="stylesheet" href="/admin/assets/index.css"></head><body></body>`)))
	last := 0
	for _, tag := range []string{`src="/admin/ext/`, `src="/admin/assets/index.js"`, `href="/admin/assets/index.css"`, `href="/admin/ext/pink.css`, "</head>"} {
		at := strings.Index(got, tag)
		if at < last {
			t.Errorf("%s is at %d, and what goes before it at %d:\n%s", tag, at, last, got)
		}
		last = at
	}
}

// An older Raspberry Pi has 32 bits, and a number that is too large for them does not compile.
func TestItCompilesFor32BitSystems(t *testing.T) {
	if testing.Short() {
		t.Skip("the first time this compiles everything for another system")
	}
	build := exec.Command("go", "build", "./...")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestThePrintedAddressOpensInABrowser(t *testing.T) {
	for addr, want := range map[string]string{
		"localhost:8080":    "http://localhost:8080",
		"192.168.1.20:8080": "http://192.168.1.20:8080",
		"[::1]:8080":        "http://[::1]:8080",
		// Every network card.
		":8080":        "http://localhost:8080",
		"0.0.0.0:8080": "http://localhost:8080",
		"[::]:8080":    "http://localhost:8080",
	} {
		if got := (&App{}).publicBase(addr); got != want {
			t.Errorf("an app at %s prints %s, want %s", addr, got, want)
		}
	}
	app := &App{cfg: Config{BaseURL: "https://example.com/"}}
	if got := app.publicBase("0.0.0.0:8080"); got != "https://example.com" {
		t.Errorf("with a BaseURL the app prints %s", got)
	}
}
