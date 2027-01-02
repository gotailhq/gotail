package admin_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"gorm.io/gorm"
)

func TestRefusalsAreWrittenForEditors(t *testing.T) {
	env := newEnv(t)
	site, home := createTestSite(t, env)
	redirectTo := func(old, url, page string) map[string]string {
		return map[string]string{"site": site, "old_path": old, "url": url, "page": page}
	}
	doJSON(t, env, "POST", "/admin/api/redirects", env.admin, redirectTo("/taken", "/x", ""))

	for _, tc := range []struct {
		path   string
		body   map[string]string
		status int
		want   string
	}{
		{"redirects", redirectTo("/a", "/x", home), 400, "Choose a page or enter a URL, not both."},
		{"redirects", redirectTo("/a", "", ""), 400, "Choose the page or enter the URL to send visitors to."},
		{"redirects", redirectTo("/a", "junk", ""), 400, "“junk” is not a URL such as https://example.com/news or a path such as /news."},
		{"redirects", redirectTo("/taken", "/y", ""), 409, "This path already has a redirect."},
		{"redirects", redirectTo("/a", "", "999"), 404, "This no longer exists: it may have been deleted in the meantime."},
		{"pages/999/publish", nil, 404, "This page no longer exists."},
		{"snippets/test_authors/999/revisions/1/restore", nil, 404, "This entry no longer exists."},
		{"snippets/gone", nil, 404, "This kind of entry no longer exists."},
		{"sites", map[string]string{"hostname": "example.com", "root_page": home}, 409, "Another site already uses the hostname example.com."},
		{"pages", map[string]string{"parent": home, "content_type": "no.Such", "title": "A", "slug": "a"}, 400, "Unknown page type."},
		{"pages", map[string]string{"parent": home, "content_type": testPageType, "title": "A", "slug": "A b"}, 400, "A slug may have only lowercase letters, digits, hyphens and underscores."},
	} {
		w, out := doJSON(t, env, "POST", "/admin/api/"+tc.path, env.admin, tc.body)
		if w.Code != tc.status || out["error"] != tc.want {
			t.Errorf("%s %v: %d %q, want %d %q", tc.path, tc.body, w.Code, out["error"], tc.status, tc.want)
		}
	}

	id := mustID(t, home)
	if _, results, _ := bulk(t, env, env.admin, "move", []uint{id}, map[string]any{"parent": id}); results[0].Error != "A page cannot be moved under itself." {
		t.Errorf("moving a page under itself: %q", results[0].Error)
	}
}

func TestServerFailuresGoToTheLog(t *testing.T) {
	env := newEnv(t)
	var log bytes.Buffer
	env.server.Logger = slog.New(slog.NewTextHandler(&log, nil))
	if err := env.db.Migrator().DropTable("test_authors"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/admin/api/snippets/test_authors"},
		{"POST", "/admin/api/snippets/test_authors"},
	} {
		log.Reset()
		w, out := doJSON(t, env, tc.method, tc.path, env.admin, map[string]string{"name": "Ada"})
		if w.Code != http.StatusInternalServerError || !strings.HasPrefix(fmt.Sprint(out["error"]), "Something went wrong") {
			t.Errorf("%s: %d %v", tc.method, w.Code, out)
		}
		if !strings.Contains(log.String(), tc.path) || !strings.Contains(log.String(), "test_authors") {
			t.Errorf("%s: the log says %q", tc.method, log.String())
		}
	}
}

// sqlState is an error of PostgreSQL.
type sqlState string

func (s sqlState) SQLState() string { return string(s) }
func (s sqlState) Error() string    { return "could not extend file (SQLSTATE " + string(s) + ")" }

// An import of the project keeps SQLite busy, or PostgreSQL is just being stopped.
func TestABusyDatabaseIsCalledThat(t *testing.T) {
	env := newEnv(t)
	var refuse error
	tried := 0
	if err := env.db.Callback().Create().Before("gorm:create").Register("test:busy", func(tx *gorm.DB) {
		tried++
		_ = tx.AddError(refuse)
	}); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{errors.New("database is locked (5) (SQLITE_BUSY)"), sqlState("57P01")} {
		refuse, tried = err, 0
		w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Ada"})
		if w.Code != http.StatusServiceUnavailable || out["error"] != "The database does not answer. Try again in a moment." {
			t.Errorf("%v: %d %v", err, w.Code, out)
		}
		if tried != 1 { // SQLite makes everybody wait for some seconds
			t.Errorf("%v: %d attempts to write, want no other one for the audit log", err, tried)
		}
	}
}

// Whoever reads that the database does not answer, or that something went wrong, looks in the wrong place.
func TestAFullDiskIsCalledThat(t *testing.T) {
	env := newEnv(t)
	signIn := func() (*httptest.ResponseRecorder, map[string]any) {
		return doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "pw-admin"})
	}
	says := func(what string, w *httptest.ResponseRecorder, out map[string]any, status int) {
		t.Helper()
		if w.Code != status || !strings.HasPrefix(fmt.Sprint(out["error"]), "The server is out of disk space.") {
			t.Errorf("%s: %d %v", what, w.Code, out)
		}
	}
	var refuse error
	if err := env.db.Callback().Create().Before("gorm:create").Register("test:full", func(tx *gorm.DB) { _ = tx.AddError(refuse) }); err != nil {
		t.Fatal(err)
	}
	full := syscall.ENOSPC
	if runtime.GOOS == "windows" {
		full = 112
	}
	for name, err := range map[string]error{
		"the database": sqlState("53100"), "the pictures": &fs.PathError{Op: "write", Path: "a.jpg", Err: full},
	} {
		refuse = err
		w, out := signIn()
		says("signing in without room for "+name, w, out, http.StatusServiceUnavailable)
		w, out = doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Ada"})
		says("saving without room for "+name, w, out, http.StatusInternalServerError)
	}
	refuse = nil
	if env.db.Dialector.Name() != "sqlite" {
		return
	}
	pool, err := env.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1) // the limit is one of the connection
	var pages int
	if err := errors.Join(env.db.Raw("PRAGMA page_count").Scan(&pages).Error, env.db.Raw(fmt.Sprint("PRAGMA max_page_count = ", pages)).Scan(&pages).Error); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if w, out := signIn(); w.Code != http.StatusOK {
			says("signing in with a full SQLite", w, out, http.StatusServiceUnavailable)
			return
		}
	}
	t.Error("the disk is never full")
}
