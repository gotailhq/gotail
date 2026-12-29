package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	stdlog "log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/core/versioning"
	"gotail.org/internal/logs"
	"gotail.org/internal/testutil"
)

func TestAppEndToEnd(t *testing.T) {
	needsTheAdmin(t)
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{
		DB:        testutil.NewMemoryDB(t),
		SiteName:  "E2E Site",
		SecretKey: testutil.SecretKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	app.Setup()

	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("root: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "<title>Home</title>") {
		t.Errorf("root body = %s", w.Body.String())
	}

	for _, p := range []string{"/admin/", "/admin/login"} {
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA %s: %d %s", p, w.Code, w.Body.String())
		}
	}

	for _, p := range []string{"/admin/api/me", "/admin/api/dashboard"} {
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("%s without a session: %d %s", p, w.Code, w.Body.String())
		}
	}

	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<urlset") {
		t.Fatalf("sitemap: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/robots.txt", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "User-agent: *") {
		t.Fatalf("robots: %d %s", w.Code, w.Body.String())
	}
}

func TestRevisionLimit(t *testing.T) {
	seed := func(t *testing.T, app *gotail.App, count int) {
		t.Helper()
		store := versioning.NewStore(app.DB())
		ctx := context.Background()
		for i := 0; i < count; i++ {
			if _, err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, "", "draft"); err != nil {
				t.Fatal(err)
			}
		}
	}
	countRevisions := func(t *testing.T, app *gotail.App) int64 {
		t.Helper()
		var n int64
		if err := app.DB().Model(&versioning.Revision{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app, gotail.DefaultRevisionMaxPerObject+10)
	app.StartJobs()
	if n := countRevisions(t, app); n != int64(gotail.DefaultRevisionMaxPerObject) {
		t.Errorf("the default cap kept %d revisions, want %d", n, gotail.DefaultRevisionMaxPerObject)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	app2, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RevisionMaxPerObject: 5})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app2, 12)
	app2.StartJobs()
	if n := countRevisions(t, app2); n != 5 {
		t.Errorf("configured cap kept %d revisions, want 5", n)
	}
	if err := app2.Close(); err != nil {
		t.Fatal(err)
	}

	// With only one, the entry that a draft was discarded would push out the draft.
	least, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RevisionMaxPerObject: 1})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, least, 12)
	least.StartJobs()
	if n := countRevisions(t, least); n != 2 {
		t.Errorf("a cap of 1 kept %d revisions, want 2", n)
	}
	if err := least.Close(); err != nil {
		t.Fatal(err)
	}

	app3, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RevisionMaxPerObject: -1})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app3, 12)
	app3.StartJobs()
	if n := countRevisions(t, app3); n != 12 {
		t.Errorf("a negative cap pruned anyway: %d revisions left, want 12", n)
	}
	if err := app3.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAuditRetention(t *testing.T) {
	const oldEntry = "old.action"
	seed := func(t *testing.T, app *gotail.App) {
		t.Helper()
		db := app.DB()
		if err := db.Create(&audit.Entry{Action: oldEntry, CreatedAt: time.Now().UTC().AddDate(0, 0, -10)}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&audit.Entry{Action: "recent.action", CreatedAt: time.Now().UTC()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(t *testing.T, app *gotail.App, action string) int64 {
		t.Helper()
		var n int64
		if err := app.DB().Model(&audit.Entry{}).Where("action = ?", action).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app)
	app.StartJobs()
	if n := count(t, app, oldEntry); n != 0 {
		t.Errorf("an entry older than the window survived the default retention: %d", n)
	}
	if n := count(t, app, "recent.action"); n != 1 {
		t.Errorf("a recent entry was purged: %d", n)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	app2, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, AuditRetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app2)
	app2.StartJobs()
	if n := count(t, app2, oldEntry); n != 1 {
		t.Errorf("a 10-day-old entry was purged with a 30-day window: %d", n)
	}
	if err := app2.Close(); err != nil {
		t.Fatal(err)
	}

	app3, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, AuditRetentionDays: -1})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app3)
	app3.StartJobs()
	if n := count(t, app3, oldEntry); n != 1 {
		t.Errorf("retention was applied despite being disabled: %d", n)
	}
	if err := app3.Close(); err != nil {
		t.Fatal(err)
	}
}

// SQLite remembers the mode of a file. Nobody has to write it into the address of the database.
func TestANewDatabaseIsFast(t *testing.T) {
	for name, c := range map[string]struct{ address, before, want string }{
		"a new one":                  {"", "", "wal"},
		"one with tables in it":      {"", "CREATE TABLE boats (id INTEGER)", "delete"},
		"one whose mode is chosen":   {"?_pragma=journal_mode(DELETE)", "", "delete"},
		"one with another parameter": {"?_pragma=busy_timeout(9000)", "", "wal"},
	} {
		file := filepath.Join(t.TempDir(), "gotail.db")
		open := func(address string) (*gorm.DB, func() error) {
			t.Helper()
			db, err := gorm.Open(sqlite.Open(file+address), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			return db, pool.Close
		}
		db, end := open(c.address)
		db.Exec(c.before)
		if err := errors.Join(start(t, db).Close(), end()); err != nil {
			t.Fatal(err)
		}
		db, end = open("")
		var mode string
		if err := db.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil || mode != c.want {
			t.Errorf("%s is in the mode %q, %v, want %q", name, mode, err, c.want)
		}
		_ = end()
	}
}

// Whoever takes a site to a server may copy gotail.db alone, without the file that SQLite keeps beside it.
func TestTheDatabaseFileIsCompleteByItself(t *testing.T) {
	defer hooks.Reset() // the search listens to them, with the clock of this test
	synctest.Test(t, func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "gotail.db")
		db, err := gorm.Open(sqlite.Open(file), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		app := start(t, db)
		app.StartJobs()
		accounts := func(when string, want int64) {
			t.Helper()
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			alone := filepath.Join(t.TempDir(), "copy.db")
			if err := os.WriteFile(alone, content, 0o600); err != nil {
				t.Fatal(err)
			}
			db, err := gorm.Open(sqlite.Open(alone), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			var n int64
			if err := db.Table("gotail_users").Count(&n).Error; err != nil || n != want {
				t.Errorf("%s the file has %d accounts, %v, want %d", when, n, err, want)
			}
		}
		if _, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", "Marsh"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute + time.Second)
		accounts("after a minute", 1)
		if _, err := auth.CreateSuperuser(db, "yann@example.com", "secret123", "Yann", "Le Goff"); err != nil {
			t.Fatal(err)
		}
		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		accounts("after the end", 2)
		if left, err := os.Stat(file + "-wal"); err != nil || left.Size() != 0 {
			t.Errorf("beside it is %v, %v", left, err)
		}
	})
}

// A program may run for months.
func TestCleaningUpGoesOnUntilClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
		if err != nil {
			t.Fatal(err)
		}
		visitor, err := auth.CreateSuperuser(app.DB(), "ada@example.com", "secret123", "Ada", "Marsh")
		if err != nil {
			t.Fatal(err)
		}
		sessions := func() (n int64) {
			t.Helper()
			if err := app.DB().Table("gotail_sessions").Count(&n).Error; err != nil {
				t.Fatal(err)
			}
			return n
		}
		signIn := func() {
			t.Helper()
			if _, err := auth.NewStore(app.DB(), testutil.SecretKey, 0).Create(visitor.ID, false); err != nil {
				t.Fatal(err)
			}
		}
		app.StartJobs()
		signIn()
		time.Sleep(23 * time.Hour)
		if n := sessions(); n != 1 {
			t.Fatalf("before the day is over there are %d sessions", n)
		}
		time.Sleep(2 * time.Hour)
		if n := sessions(); n != 0 {
			t.Errorf("a day later %d ended sessions are left", n)
		}
		signIn()
		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(48 * time.Hour)
		if n := sessions(); n != 1 {
			t.Errorf("after Close the app still cleans up: %d sessions", n)
		}
	})
}

func TestDisableAuditConfig(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, SiteName: "Quiet", DisableAudit: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	// A sign-in is recorded by its own handler, not by the middleware.
	login := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin-1"}`))
	req.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(login, req)
	if login.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", login.Code, login.Body.String())
	}
	cookie := ""
	for _, c := range login.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c.Value
		}
	}
	if cookie == "" {
		t.Fatalf("no session cookie in %v", login.Result().Cookies())
	}

	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		app.Handler().ServeHTTP(w, r)
		return w
	}

	if w := get("/admin/api/me"); w.Code != http.StatusOK {
		t.Errorf("the admin is not usable with auditing off: /me = %d %s", w.Code, w.Body.String())
	}
	if w := get("/admin/api/settings"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"audit":false`) {
		t.Errorf("Settings still offers the audit log: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/admin/api/audit", "/admin/api/audit/actions", "/admin/api/audit/export.csv"} {
		if w := get(path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d with auditing off, want 404", path, w.Code)
		}
	}

	var recorded int64
	if err := app.DB().Model(&audit.Entry{}).Count(&recorded).Error; err != nil {
		t.Fatalf("the audit table is not there: %v", err)
	}
	if recorded != 0 {
		t.Errorf("%d entries were recorded with auditing off", recorded)
	}
}

func TestCreateSuperuser(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	u, err := app.CreateSuperuser("admin@example.com", "secret123", "Admin", "User")
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	if u.Email != "admin@example.com" || !u.IsSuperuser {
		t.Fatalf("created user = %+v", u)
	}

	if _, err := app.CreateSuperuser("other@example.com", "pw", "O", "T"); !errors.Is(err, gotail.ErrSuperuserExists) {
		t.Fatalf("second create: %v (want ErrSuperuserExists)", err)
	}
}

func TestMaintenanceLogFollowsDebug(t *testing.T) {
	for _, c := range []struct {
		name  string
		debug bool
		want  bool
	}{
		{name: "without debug", debug: false, want: false},
		{name: "with debug", debug: true, want: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var logged bytes.Buffer
			restore := captureDefaultLog(&logged)
			defer restore()

			app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Debug: c.debug})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()

			old := &audit.Entry{Action: "old.action", CreatedAt: time.Now().UTC().AddDate(0, 0, -10)}
			if err := app.DB().Create(old).Error; err != nil {
				t.Fatal(err)
			}
			app.StartJobs()

			var left int64
			if err := app.DB().Model(&audit.Entry{}).Where("action = ?", "old.action").Count(&left).Error; err != nil {
				t.Fatal(err)
			}
			if left != 0 {
				t.Fatalf("the old entry was not purged, so there was nothing to log: %d left", left)
			}
			if got := strings.Contains(logged.String(), "removed old entries of the audit log"); got != c.want {
				t.Errorf("logged = %v, want %v: %q", got, c.want, logged.String())
			}
		})
	}
}

type noCounters struct{ cache.Cache }

func (noCounters) Incr(context.Context, string) (int64, error) { return 0, errors.New("no counters") }

type stuckStorage struct{ media.StorageBackend }

func (stuckStorage) Delete(context.Context, string) error { return errors.New("disk is stuck") }

func TestALoggerOfYourOwnGetsEverything(t *testing.T) {
	t.Chdir(t.TempDir())
	var elsewhere, logged bytes.Buffer
	defer captureDefaultLog(&elsewhere)() // what goes to the log package gets there, too
	hooks.AfterSave(func(context.Context, *page.BasePage) error { return errors.New("a hook has failed") })
	defer hooks.Reset()

	project := startProject(t, gotail.Config{
		DB: testutil.NewTestDB(t), SecretKey: "short",
		Logger:  slog.New(slog.NewTextHandler(&logged, nil)),
		Cache:   noCounters{cache.NewMemory()},
		Storage: stuckStorage{media.NewLocalBackend("media")},
	}, map[string]string{"contact.html": `{{.Nonsense}}`}, &contact{})
	defer logs.UseDefault(nil)
	project.publish(project.home, "contact", &contact{})
	project.visit("/contact")
	if err := project.DB().Create(&audit.Entry{Action: "old.action", CreatedAt: time.Now().UTC().AddDate(0, 0, -10)}).Error; err != nil {
		t.Fatal(err)
	}
	project.StartJobs()
	doc, err := project.Media().UploadDocument(t.Context(), media.Document{Title: "a"}, strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := project.Media().DeleteDocument(t.Context(), doc.ID); err != nil {
		t.Fatal(err)
	}
	var body streamfield.Schema[noBlocks]
	if err := json.Unmarshal([]byte(`{"items":[{"type":"gone","value":"a"}]}`), &body); err != nil {
		t.Fatal(err)
	}
	body.HTML()

	for _, want := range []string{
		"shorter than it should be", "removed old entries of the audit log", "a hook has failed", "bumping the sites counter",
		"site: server error", "disk is stuck", "blocks left out",
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the logger does not hear of: %s", want)
		}
	}
	if elsewhere.Len() > 0 {
		t.Errorf("this went elsewhere:\n%s", &elsewhere)
	}
}

type noBlocks struct{}

func (noBlocks) Blocks() []streamfield.Block { return nil }

func TestNewProjectHasADefaultSite(t *testing.T) {
	env := newEnv(t)
	w, out := env.do(t, "GET", "/admin/api/sites", "")
	sites, _ := out["sites"].([]any)
	if w.Code != http.StatusOK || len(sites) != 1 || sites[0].(map[string]any)["is_default_site"] != true {
		t.Errorf("sites of a new project: %d %s", w.Code, w.Body.String())
	}
}

func TestDefaultDatabaseIsGotailDb(t *testing.T) {
	t.Chdir(t.TempDir())

	app, err := gotail.New(gotail.Config{SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("gotail.db"); err != nil {
		t.Fatalf("no gotail.db after New: %v", err)
	}
	if !app.DB().Migrator().HasTable(&page.BasePage{}) {
		t.Error("the default database was not migrated")
	}
	if err := app.Close(); err != nil {
		t.Errorf("closing the app: %v", err)
	}
}

func TestPassedDatabaseIsLeftOpen(t *testing.T) {
	db := testutil.NewMemoryDB(t)

	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasTable(&page.BasePage{}) {
		t.Error("the passed database was not migrated")
	}
	if err := app.Close(); err != nil {
		t.Fatalf("closing the app: %v", err)
	}
	if err := db.Exec("SELECT 1").Error; err != nil {
		t.Errorf("the passed database was closed with the app: %v", err)
	}
}

func TestTheSiteComesBackWithItsDatabase(t *testing.T) {
	env := newEnv(t)
	away := false
	err := env.app.DB().Callback().Query().Before("gorm:query").Register("away", func(tx *gorm.DB) {
		if away {
			_ = tx.AddError(errors.New("connection refused"))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	env.app.ReloadSite()
	away = true
	if w := visit(env.app, "/"); w.Code != 500 {
		t.Errorf("without the database a visitor gets %d, want 500", w.Code)
	}
	away = false
	if w := visit(env.app, "/"); w.Code != 200 {
		t.Errorf("with the database back a visitor gets %d", w.Code)
	}
}

// GORM logs a row that is not found as an error, which reads like a broken site.
func TestNothingIsLoggedWhenAllIsWell(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	var printed bytes.Buffer
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "site.db")), &gorm.Config{
		Logger: logger.New(stdlog.New(&printed, "", 0), logger.Config{LogLevel: logger.Warn}),
	})
	if err != nil {
		t.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey, BaseURL: "https://main.test"})
	if err != nil {
		t.Fatal(err)
	}
	app.Setup()
	if _, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	token := signIn(t, app, "ada@example.com", "secret123")

	for _, tc := range []struct {
		method, path, cookie, body string
		status                     int
	}{
		{"GET", "/", "", "", 200},
		{"GET", "/missing", "", "", 404},
		{"GET", "/admin/api/me", "an old session", "", 401},
		{"POST", "/admin/api/login", "", `{"email":"nobody@example.com","password":"x"}`, 401},
		{"POST", "/admin/api/pages", token, `{"content_type":"e2e.E2EPage","title":"News","slug":"news","parent":"2"}`, 201},
		{"POST", "/admin/api/sites", token, `{"hostname":"example.com","root_page":"3"}`, 201},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tc.cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}

	_ = app.Close()
	if conn, err := db.DB(); err == nil {
		_ = conn.Close()
	}
	if printed.Len() > 0 {
		t.Errorf("GORM logged:\n%s", &printed)
	}
}

func TestRunReportsATakenAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	app := adminApp(t, gotail.Config{})
	if err := app.Run(l.Addr().String()); err == nil {
		t.Error("Run gave no error for an address in use")
	}
}

// panickyLog is a log of a project that sends what it hears to somewhere else, and has no client for that yet.
type panickyLog struct{ slog.Handler }

func (panickyLog) Enabled(context.Context, slog.Level) bool  { return true }
func (panickyLog) Handle(context.Context, slog.Record) error { panic("no client") }

func TestALogThatPanicsDoesNotEndTheProgram(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Logger: slog.New(panickyLog{slog.DiscardHandler})})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	defer logs.UseDefault(nil)
	old := &audit.Entry{Action: "old.action", CreatedAt: time.Now().UTC().AddDate(-1, 0, 0)}
	if err := app.DB().Create(old).Error; err != nil {
		t.Fatal(err)
	}
	silent, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	defer func(stderr *os.File) { os.Stderr = stderr }(os.Stderr)
	os.Stderr = silent
	app.StartJobs()
	if err := app.DB().First(old, old.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("the work is not done: %v", err)
	}
}
