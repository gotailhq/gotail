package gotail

import (
	"context"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotailhq/gotail/internal/testutil"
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
	go func() { stopped <- serve(ctx, l, handler) }()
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
}

func TestAdminTagsPrecedeTheBundle(t *testing.T) {
	x := newAdminExtras(false)
	html := []byte(`<head><link rel="modulepreload" href="/admin/assets/index.js">` +
		`<script type="module" src="/admin/assets/index.js"></script></head><body></body>`)
	got := string(x.inject(html))
	i, j := strings.Index(got, "/admin/ext/"), strings.Index(got, `<script type="module" src="/admin/assets/`)
	if i < 0 || j < 0 || i > j {
		t.Errorf("the tags are not before the bundle: tags at %d, bundle at %d:\n%s", i, j, got)
	}
}
