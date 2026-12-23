package gotail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gotailhq/gotail/core/cache"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/rbac"
	"gorm.io/gorm"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

// e2eTemplatePath is the template file that TestMain writes.
var e2eTemplatePath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gotail-e2e")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	e2eTemplatePath = filepath.Join(dir, "e2e.html")
	const html = `<html><title>{{.Title}}</title><p>{{.Body}}</p></html>`
	if err := os.WriteFile(e2eTemplatePath, []byte(html), 0o644); err != nil {
		log.Fatal(err)
	}
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	os.Exit(m.Run())
}

type e2ePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p e2ePage) ContentType() string          { return "e2e.E2EPage" }
func (p e2ePage) AllowedParentTypes() []string { return nil }
func (p e2ePage) AllowedChildTypes() []string  { return nil }

func (p e2ePage) TemplatePath() string { return e2eTemplatePath }

func TestAppEndToEnd(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := New(Config{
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
	seed := func(t *testing.T, app *App, count int) {
		t.Helper()
		store := versioning.NewStore(app.DB())
		ctx := context.Background()
		for i := 0; i < count; i++ {
			if _, err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, "", "draft"); err != nil {
				t.Fatal(err)
			}
		}
	}
	countRevisions := func(t *testing.T, app *App) int64 {
		t.Helper()
		var n int64
		if err := app.DB().Model(&versioning.Revision{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app, DefaultRevisionMaxPerObject+10)
	app.PruneRevisions()
	if n := countRevisions(t, app); n != int64(DefaultRevisionMaxPerObject) {
		t.Errorf("the default cap kept %d revisions, want %d", n, DefaultRevisionMaxPerObject)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	app2, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RevisionMaxPerObject: 5})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app2, 12)
	app2.PruneRevisions()
	if n := countRevisions(t, app2); n != 5 {
		t.Errorf("configured cap kept %d revisions, want 5", n)
	}
	if err := app2.Close(); err != nil {
		t.Fatal(err)
	}

	app3, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RevisionMaxPerObject: -1})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app3, 12)
	app3.PruneRevisions()
	if n := countRevisions(t, app3); n != 12 {
		t.Errorf("a negative cap pruned anyway: %d revisions left, want 12", n)
	}
	if err := app3.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAuditRetention(t *testing.T) {
	const oldEntry = "old.action"
	seed := func(t *testing.T, app *App) {
		t.Helper()
		db := app.DB()
		if err := db.Create(&audit.Entry{Action: oldEntry, CreatedAt: time.Now().UTC().AddDate(0, 0, -10)}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&audit.Entry{Action: "recent.action", CreatedAt: time.Now().UTC()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(t *testing.T, app *App, action string) int64 {
		t.Helper()
		var n int64
		if err := app.DB().Model(&audit.Entry{}).Where("action = ?", action).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app)
	app.StartAuditRetention()
	if n := count(t, app, oldEntry); n != 0 {
		t.Errorf("an entry older than the window survived the default retention: %d", n)
	}
	if n := count(t, app, "recent.action"); n != 1 {
		t.Errorf("a recent entry was purged: %d", n)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	app2, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, AuditRetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app2)
	app2.StartAuditRetention()
	if n := count(t, app2, oldEntry); n != 1 {
		t.Errorf("a 10-day-old entry was purged with a 30-day window: %d", n)
	}
	if err := app2.Close(); err != nil {
		t.Fatal(err)
	}

	app3, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, AuditRetentionDays: -1})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app3)
	app3.StartAuditRetention()
	if n := count(t, app3, oldEntry); n != 1 {
		t.Errorf("retention was applied despite being disabled: %d", n)
	}
	if err := app3.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDisableAuditConfig(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, SiteName: "Quiet", DisableAudit: true})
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
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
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

	if _, err := app.CreateSuperuser("other@example.com", "pw", "O", "T"); !errors.Is(err, ErrSuperuserExists) {
		t.Fatalf("second create: %v (want ErrSuperuserExists)", err)
	}
}

// newCacheEnv returns an app, a store and the page the default site points at.
func newCacheEnv(t *testing.T) (*App, *page.Store, *page.BasePage) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, SiteName: "Cache"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()

	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	siteHome, err := store.GetPage(context.Background(), site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}
	return app, store, siteHome
}

// mkPage creates and publishes a page, then reads it back so that it knows its URL.
func mkPage(t *testing.T, store *page.Store, parent *page.BasePage, title, slug string) *page.BasePage {
	t.Helper()
	p := &e2ePage{}
	p.Title, p.Slug = title, slug
	if err := store.CreatePage(context.Background(), parent, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetPage(context.Background(), p.GetBasePage().ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPageURLReflectsSiteChange(t *testing.T) {
	_, store, home := newCacheEnv(t)
	ctx := context.Background()
	other := mkPage(t, store, home, "Other", "other")

	// Prime the cache.
	if got := other.GetURL(); got != "/other" {
		t.Fatalf("initial URL = %q, want /other", got)
	}

	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = other.ID
	if err := store.UpdateSite(ctx, *site); err != nil {
		t.Fatal(err)
	}

	reloaded, err := store.GetPage(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.GetURL(); got != "/" {
		t.Errorf("URL after re-pointing the default site = %q, want / â€” the "+
			"cached site was not invalidated", got)
	}
}

func TestServingReflectsSiteChange(t *testing.T) {
	app, store, home := newCacheEnv(t)
	ctx := context.Background()

	section := mkPage(t, store, home, "Section", "section")

	get := func(path string) int {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}

	// Warm the site cache through a real request.
	if code := get("/section"); code != http.StatusOK {
		t.Fatalf("GET /section = %d, want 200", code)
	}

	// The section becomes the site's root: it serves "/" and no longer /section.
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = section.ID
	if err := store.UpdateSite(ctx, *site); err != nil {
		t.Fatal(err)
	}

	if code := get("/"); code != http.StatusOK {
		t.Errorf("GET / = %d after re-pointing the site, want 200", code)
	}
	if code := get("/section"); code == http.StatusOK {
		t.Errorf("GET /section still serves after the site root moved to it")
	}
}

func TestSecretKeyIsRequired(t *testing.T) {
	for _, key := range []string{"", "   ", "\t\n"} {
		app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: key})
		if err == nil {
			app.Close()
			t.Errorf("a key of %q was accepted", key)
			continue
		}
		if !strings.Contains(err.Error(), "SecretKey") {
			t.Errorf("the error does not name the field: %v", err)
		}
	}
}

func TestSecretKeyShortIsWarnedNotRefused(t *testing.T) {
	var logged bytes.Buffer
	restore := captureDefaultLog(&logged)
	defer restore()

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: "short"})
	if err != nil {
		t.Fatalf("a short key must not be refused: %v", err)
	}
	defer app.Close()

	if !strings.Contains(logged.String(), "shorter than it should be") {
		t.Errorf("a short key was not warned about: %q", logged.String())
	}
	if !strings.Contains(logged.String(), "length=5") {
		t.Errorf("the warning does not say how short: %q", logged.String())
	}
}

func TestSecretKeyLongIsQuiet(t *testing.T) {
	var logged bytes.Buffer
	restore := captureDefaultLog(&logged)
	defer restore()

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if logged.Len() != 0 {
		t.Errorf("a long key was warned about: %q", logged.String())
	}

	logged.Reset()
	exact, err := New(Config{
		DB:        testutil.NewMemoryDB(t),
		SecretKey: strings.Repeat("x", SecretKeyMinLength),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer exact.Close()
	if logged.Len() != 0 {
		t.Errorf("a key of exactly the minimum was warned about: %q", logged.String())
	}
}

// captureDefaultLog points slog's default logger at buf and returns a func to undo that.
func captureDefaultLog(buf *bytes.Buffer) func() {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	return func() { slog.SetDefault(prev) }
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

			app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Debug: c.debug})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()

			old := &audit.Entry{Action: "old.action", CreatedAt: time.Now().UTC().AddDate(0, 0, -10)}
			if err := app.DB().Create(old).Error; err != nil {
				t.Fatal(err)
			}
			app.StartAuditRetention()

			var left int64
			if err := app.DB().Model(&audit.Entry{}).Where("action = ?", "old.action").Count(&left).Error; err != nil {
				t.Fatal(err)
			}
			if left != 0 {
				t.Fatalf("the old entry was not purged, so there was nothing to log: %d left", left)
			}
			if got := strings.Contains(logged.String(), "purged audit log"); got != c.want {
				t.Errorf("logged = %v, want %v: %q", got, c.want, logged.String())
			}
		})
	}
}

func TestSecurityHeaders(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	// The headers must reach the project's own routes too.
	app.Mux().HandleFunc("GET /custom", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	for _, path := range []string{"/custom", "/admin/", "/admin/api/me", "/nope"} {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		for header, want := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"X-Frame-Options":        "DENY",
			"Referrer-Policy":        "strict-origin-when-cross-origin",
		} {
			if got := w.Header().Get(header); got != want {
				t.Errorf("%s: %s = %q, want %q", path, header, got, want)
			}
		}
		if hsts := w.Header().Get("Strict-Transport-Security"); hsts != "" {
			t.Errorf("%s: sent HSTS without an HTTPS base URL: %q", path, hsts)
		}
	}
}

func TestAdminContentSecurityPolicy(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	for _, path := range []string{"/admin/", "/admin/assets/index.js", "/admin/pages"} {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		csp := w.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Errorf("%s: no content security policy", path)
			continue
		}
		if !strings.Contains(csp, "script-src 'self'") {
			t.Errorf("%s: script-src is not 'self': %q", path, csp)
		}
		if strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
			t.Errorf("%s: script-src allows inline script: %q", path, csp)
		}
		if !strings.Contains(csp, "script-src-attr 'none'") {
			t.Errorf("%s: inline event handlers are not refused: %q", path, csp)
		}
	}

	for _, path := range []string{"/", "/admin/api/me", "/nope"} {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if csp := w.Header().Get("Content-Security-Policy"); csp != "" {
			t.Errorf("%s: sent a policy outside the admin: %q", path, csp)
		}
	}
}

type cdnStorage struct{ *media.LocalBackend }

func (cdnStorage) URL(path string) string { return "https://cdn.example.com/files/" + path }

func TestTheAdminShowsImagesOfAnotherOrigin(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: cdnStorage{media.NewLocalBackend(t.TempDir())}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/admin/", nil))
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data: blob: https://cdn.example.com;") {
		t.Errorf("the policy blocks the images: %s", csp)
	}
}

func TestSecurityHeadersHSTSOverHTTPS(t *testing.T) {
	app, err := New(Config{
		DB:        testutil.NewMemoryDB(t),
		SecretKey: testutil.SecretKey,
		BaseURL:   "https://example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if hsts := w.Header().Get("Strict-Transport-Security"); !strings.Contains(hsts, "max-age=") {
		t.Errorf("no HSTS over an HTTPS base URL: %q", hsts)
	}
}

// searchEnv is an app with a signed-in admin.
type searchEnv struct {
	app    *App
	cookie string
}

func newSearchEnv(t *testing.T, more ...page.PageInterface) *searchEnv {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	for _, p := range more {
		page.RegisterPageType(p)
	}

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SiteName: "Search", SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Setup()

	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/admin/api/login",
		strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin"}`))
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
		t.Fatal("sign-in set no session cookie")
	}
	return &searchEnv{app: app, cookie: cookie}
}

// do runs one admin API request and decodes the JSON answer.
func (e *searchEnv) do(t *testing.T, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	reader := strings.NewReader(body)
	req := httptest.NewRequest(method, path, reader)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: e.cookie})
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.app.Handler().ServeHTTP(w, req)
	out := map[string]any{}
	if b := w.Body.Bytes(); len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return w, out
}

// search runs the admin's search endpoint and returns the result titles.
func (e *searchEnv) search(t *testing.T, q string) []string {
	t.Helper()
	w, out := e.do(t, "GET", "/admin/api/search?q="+q, "")
	if w.Code != http.StatusOK {
		t.Fatalf("search %q: %d %s", q, w.Code, w.Body.String())
	}
	rows, _ := out["results"].([]any)
	titles := make([]string, 0, len(rows))
	for _, r := range rows {
		row, _ := r.(map[string]any)
		titles = append(titles, strings.TrimSpace(toString(row["title"])))
	}
	return titles
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

func (e *searchEnv) has(t *testing.T, q, title string) bool {
	t.Helper()
	for _, got := range e.search(t, q) {
		if got == title {
			return true
		}
	}
	return false
}

func TestNewProjectHasADefaultSite(t *testing.T) {
	env := newSearchEnv(t)
	w, out := env.do(t, "GET", "/admin/api/sites", "")
	sites, _ := out["sites"].([]any)
	if w.Code != http.StatusOK || len(sites) != 1 || sites[0].(map[string]any)["is_default_site"] != true {
		t.Errorf("sites of a new project: %d %s", w.Code, w.Body.String())
	}
}

type blocksBody struct{}

func (blocksBody) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.BlockQuoteBlock{}}
}

type blocksPage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[blocksBody] `json:"body"`
}

func (blocksPage) ContentType() string          { return "e2e.BlocksPage" }
func (blocksPage) AllowedParentTypes() []string { return nil }
func (blocksPage) AllowedChildTypes() []string  { return nil }
func (blocksPage) TemplatePath() string         { return blocksTemplatePath }

var blocksTemplatePath string

func TestSavedBlocksReachThePublicPage(t *testing.T) {
	blocksTemplatePath = filepath.Join(t.TempDir(), "blocks.html")
	if err := os.WriteFile(blocksTemplatePath, []byte(`<main>{{.Body.Content}}</main>`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newSearchEnv(t, &blocksPage{})
	_, home, err := env.app.SiteRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w, out := env.do(t, "POST", "/admin/api/pages",
		fmt.Sprintf(`{"parent":"%d","content_type":"e2e.BlocksPage","title":"Blocks","slug":"blocks"}`, home.ID))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	api := fmt.Sprint("/admin/api/pages/", out["id"])

	_, out = env.do(t, "GET", api, "")
	offered := ""
	for _, raw := range out["fields"].([]any) {
		if f := raw.(map[string]any); f["name"] == "body" {
			offered = toString(f["kind"])
			for _, b := range f["allowed_blocks"].([]any) {
				offered += " " + toString(b.(map[string]any)["type"])
			}
		}
	}
	if offered != "stream rich_text block_quote" {
		t.Errorf("the body is offered as %q", offered)
	}

	save := func(items string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"title": "Blocks", "slug": "blocks", "body": `{"items":[` + items + `]}`})
		return env.do(t, "PUT", api, string(body))
	}
	if w, _ := save(`{"type":"block_quote","value":{"content":"A quote","citation":"Ada"}},{"type":"rich_text","value":{"html":"<p>Some <b>bold</b> text</p>"}}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	for _, blockType := range []string{"no_such_block", "char"} {
		if w, out := save(`{"type":"` + blockType + `","value":{"value":"x"}}`); w.Code != http.StatusBadRequest || fmt.Sprint(out["fields"]) != "[body]" {
			t.Errorf("a %s block: %d %s, want 400 blaming body", blockType, w.Code, w.Body.String())
		}
	}
	if w, _ := env.do(t, "POST", api+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	env.app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/blocks", nil))
	quote, text, _ := strings.Cut(w.Body.String(), "Some <b>bold</b> text")
	if w.Code != http.StatusOK || !strings.Contains(quote, "A quote") || text == "" {
		t.Errorf("a visitor gets %d %q, want the quote and then the text", w.Code, w.Body.String())
	}
}

func TestPageSavesReachTheSearchIndex(t *testing.T) {
	env := newSearchEnv(t)

	w, out := env.do(t, "POST", "/admin/api/pages", `{"parent":"1","content_type":"e2e.E2EPage","title":"Invoice notes","slug":"invoice-notes"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	id := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// An unpublished page is found, as a draft.
	rows := env.search(t, "invoice")
	if len(rows) != 1 || rows[0] != "Invoice notes" {
		t.Fatalf("a newly created page is not findable: %v", rows)
	}
	hits, err := env.app.Search().Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Page || hits[0].Live {
		t.Fatalf("an unpublished page hit = %+v, want a page that is not live", hits)
	}

	if w, _ := env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"march paperwork"}`); w.Code != http.StatusOK {
		t.Fatalf("fill the page: %d %s", w.Code, w.Body.String())
	}
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	hits, err = env.app.Search().Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Live {
		t.Fatalf("after publishing, the hit = %+v, want live", hits)
	}

	w, _ = env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"a completely different subject"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "subject", "Invoice notes") {
		t.Error("the draft of a live page was indexed")
	}
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish the edit: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "paperwork", "Invoice notes") {
		t.Error("the text a page no longer has still matches it")
	}
	if !env.has(t, "subject", "Invoice notes") {
		t.Error("an edited body was not indexed")
	}

	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/unpublish", ""); w.Code != http.StatusOK {
		t.Fatalf("unpublish: %d %s", w.Code, w.Body.String())
	}
	hits, err = env.app.Search().Search(context.Background(), "subject", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}

	if w, _ := env.do(t, "DELETE", "/admin/api/pages/"+id, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if titles := env.search(t, "subject"); len(titles) != 0 {
		t.Errorf("a deleted page is still findable: %v", titles)
	}
}

func TestPagesSavedOutsideTheAdminAreIndexed(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := New(Config{DB: testutil.NewMemoryDB(t), SiteName: "Search", SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	store := page.NewStore(app.DB())
	ctx := context.Background()
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	p := &e2ePage{}
	p.Title = "Written by the project"
	p.Slug = "by-code"
	p.Body = "a paragraph about aardvarks"
	if err := store.CreatePage(ctx, home, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	hits, err := app.Search().Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Title != "Written by the project" || !hits[0].Live {
		t.Fatalf("a page saved through the store was not indexed: %+v", hits)
	}

	obj, err := page.MaterializePage(ctx, app.DB(), p.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Unpublish(ctx, obj); err != nil {
		t.Fatal(err)
	}
	hits, err = app.Search().Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}
}

func TestChooserResolversAreInstalled(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted
	page.RegisterPageType(&apiOnlyPage{}) // not templated: content with no URL
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	app, err := New(Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Choosers", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	ctx := context.Background()
	info := streamfield.ResolversFrom(ctx).PageInfo
	if info == nil {
		t.Fatal("no page-info resolver: a constrained page chooser could not check anything")
	}
	if streamfield.ResolversFrom(ctx).DocumentType == nil || streamfield.ResolversFrom(ctx).ImageType == nil {
		t.Error("no media-type resolver: a constrained document or image chooser could not check anything")
	}

	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	contentType, live, err := info(ctx, home.ID)
	if err != nil || contentType != home.ContentType || live != home.Live {
		t.Errorf("page info = %q/%v (%v), want %q/%v", contentType, live, err, home.ContentType, home.Live)
	}

	create := func(p page.PageInterface, publish bool) *page.BasePage {
		t.Helper()
		if err := store.CreatePage(ctx, home, p); err != nil {
			t.Fatal(err)
		}
		if publish {
			if err := store.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.GetPage(ctx, p.GetBasePage().ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	accepted := &webTestPage{}
	accepted.Title, accepted.Slug = "Accepted", "accepted"
	livePage := create(accepted, true)

	draft := &webTestPage{}
	draft.Title, draft.Slug = "Draft", "draft"
	draftPage := create(draft, false)

	other := &apiOnlyPage{}
	other.Title, other.Slug = "Other", "other"
	otherPage := create(other, true)

	if _, ok := streamfield.LookupBlock("page_chooser.webtest"); !ok {
		blocks.RegisterPageChooser("page_chooser.webtest", &webTestPage{})
	}

	render := func(id uint) (string, error) {
		t.Helper()
		b, ok := streamfield.LookupBlock("page_chooser.webtest")
		if !ok {
			t.Fatal("page_chooser.webtest is not registered")
		}
		if err := json.Unmarshal(streamfield.ObjectPayload(b, []byte(strconv.FormatUint(uint64(id), 10))), b); err != nil {
			t.Fatal(err)
		}
		out, err := b.RenderPublic(ctx)
		return string(out), err
	}

	out, err := render(livePage.ID)
	if err != nil || !strings.Contains(out, "href=") || !strings.Contains(out, "accepted") {
		t.Errorf("an accepted live page rendered %q, %v", out, err)
	}

	if out, err := render(draftPage.ID); err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	if out, err := render(otherPage.ID); err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	// A broken reference is reported, not hidden.
	if _, err := render(9999); err == nil {
		t.Error("a missing page should be reported")
	}

	img := &media.Image{Title: "Holiday", File: "holiday.png", MimeType: "image/png"}
	if err := app.mediaStore.CreateImage(ctx, img); err != nil {
		t.Fatal(err)
	}
	if got := media.DocumentRef(img.ID).HTML(); got != "" {
		t.Errorf("a missing document shows the image with its id: %s", got)
	}
	if typ, err := streamfield.ResolversFrom(ctx).DocumentType(ctx, img.ID); err == nil {
		t.Errorf("a missing document has the type of the image with its id: %s", typ)
	}
}

func TestPublicSiteErrorPages(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("templates/404.html", `<title>{{.Title}}</title><p>Nowhere: {{.Path}}</p>`)

	t.Chdir(dir)

	newApp := func(cfg Config) (*App, http.Handler) {
		t.Helper()
		cfg.DB = testutil.NewMemoryDB(t)
		if cfg.MediaDir == "" {
			cfg.MediaDir = t.TempDir()
		}
		app, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app, app.Handler()
	}

	get := func(engine http.Handler, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	_, engine := newApp(Config{SecretKey: testutil.SecretKey, SiteName: "Error Test"})
	w := get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	if body := w.Body.String(); !strings.Contains(body, "<title>404 Not Found</title>") || !strings.Contains(body, "Nowhere: /nowhere") {
		t.Errorf("404 body = %s", body)
	}

	// Without a template of its own the project gets the shipped page.
	t.Chdir(t.TempDir())
	_, engine = newApp(Config{SecretKey: testutil.SecretKey})
	w = get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "This page could not be found") {
		t.Errorf("shipped 404 = %s", body)
	}
}

// fakeSearch is a search backend that records what it was asked to do.
type fakeSearch struct {
	mu       sync.Mutex
	indexed  map[string]string // "type/id" -> body
	rebuilt  bool
	queries  []string
	answered []search.SearchResult
}

func newFakeSearch(hits ...search.SearchResult) *fakeSearch {
	return &fakeSearch{indexed: map[string]string{}, answered: hits}
}

func (f *fakeSearch) Index(_ context.Context, entries ...search.Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range entries {
		f.indexed[e.Type+"/"+itoa(e.ID)] = e.Body
	}
	return nil
}

func (f *fakeSearch) Remove(_ context.Context, contentType string, ids ...uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		delete(f.indexed, contentType+"/"+itoa(id))
	}
	return nil
}

func (f *fakeSearch) Search(_ context.Context, query string, _ search.SearchOptions) ([]search.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	return f.answered, nil
}

func (f *fakeSearch) Clear(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebuilt = true
	return nil
}

func (f *fakeSearch) indexedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.indexed)
}

// fakeStorage is a storage backend in memory, with its own public URLs.
type fakeStorage struct {
	mu    sync.Mutex
	files map[string][]byte
	saved []string
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{files: map[string][]byte{}}
}

func (f *fakeStorage) Save(_ context.Context, path string, reader io.Reader) error {
	data, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = data
	f.saved = append(f.saved, path)
	return nil
}

func (f *fakeStorage) Get(_ context.Context, path string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.files[path]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *fakeStorage) Delete(_ context.Context, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, path)
	return nil
}

func (f *fakeStorage) URL(path string) string { return "https://files.example/" + path }

func (f *fakeStorage) Exists(_ context.Context, path string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[path]
	return ok, nil
}

func (f *fakeStorage) savedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saved)
}

func TestCustomSearchBackendIsUsed(t *testing.T) {
	fake := newFakeSearch(search.SearchResult{ContentType: "e2e.E2EPage", ID: 9, Title: "From the backend"})
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if app.Search().Backend() != search.SearchBackend(fake) {
		t.Fatal("the app does not answer with the configured search backend")
	}
	if !fake.rebuilt {
		t.Error("Setup did not rebuild through the configured backend")
	}
	before := fake.indexedCount()
	if before == 0 {
		t.Error("Setup indexed nothing through the configured backend")
	}

	if err := app.Search().Index(context.Background(), search.Entry{
		Type: "e2e.E2EPage", ID: 9, Title: "From a page", Body: "the body text",
	}); err != nil {
		t.Fatal(err)
	}
	if fake.indexedCount() != before+1 || fake.indexed["e2e.E2EPage/9"] != "the body text" {
		t.Errorf("the backend holds %d entries (%v), want one more", fake.indexedCount(), fake.indexed)
	}

	hits, err := app.Search().Search(context.Background(), "anything", search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.queries) != 1 || len(hits) != 1 || hits[0].Title != "From the backend" {
		t.Errorf("queries = %v, hits = %+v", fake.queries, hits)
	}
}

func TestCustomStorageBackendIsUsed(t *testing.T) {
	storage := newFakeStorage()
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: storage})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		// The backend is process-wide: reset it for the next test.
		media.UseDefaultStorage(nil)
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	if got := (media.Image{File: "images/original/pic.png"}).URL(); got != "https://files.example/images/original/pic.png" {
		t.Errorf("image URL = %q, want the backend's", got)
	}

	cookie := signIn(t, app, "admin@test.dev", "pw-admin-1")
	uploaded := uploadImage(t, app, cookie)
	if storage.savedCount() == 0 {
		t.Fatal("the upload did not reach the configured backend")
	}
	if !strings.HasPrefix(uploaded, "https://files.example/") {
		t.Errorf("the uploaded image's URL = %q, want the backend's", uploaded)
	}
}

func TestMediaDirRootsTheDefaultStorage(t *testing.T) {
	dir := t.TempDir()
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		media.UseDefaultStorage(nil) // process-wide: reset it for the next test
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	cookie := signIn(t, app, "admin@test.dev", "pw-admin-1")
	fileURL := uploadImage(t, app, cookie)
	if !strings.HasPrefix(fileURL, "/media/") {
		t.Fatalf("the upload's URL = %q, want the disk backend's /media URL", fileURL)
	}

	stored := filepath.FromSlash(strings.TrimPrefix(fileURL, "/media/"))
	path := filepath.Join(dir, stored)
	if info, err := os.Stat(path); err != nil {
		t.Errorf("the upload is not under MediaDir: %v", err)
	} else if info.IsDir() {
		t.Errorf("the upload is a directory, not a file: %s", path)
	}
}

// signIn returns the session cookie for an account.
func signIn(t *testing.T, app *App, email, password string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/login", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	t.Fatalf("no session cookie in %v", w.Result().Cookies())
	return ""
}

// uploadImage posts a small PNG through the admin API and returns its public URL.
func uploadImage(t *testing.T, app *App, cookie string) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", "pic.png")
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			img.Set(x, y, color.RGBA{R: 10, G: 120, B: 200, A: 255})
		}
	}
	if err := png.Encode(part, img); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/media/upload", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Image struct {
			FileURL string `json:"file_url"`
		} `json:"image"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("upload answer: %v (%s)", err, w.Body.String())
	}
	if out.Image.FileURL == "" {
		t.Fatalf("no file_url in %s", w.Body.String())
	}
	return out.Image.FileURL
}

func itoa(id uint) string {
	if id == 0 {
		return "0"
	}
	var digits []byte
	for id > 0 {
		digits = append([]byte{byte('0' + id%10)}, digits...)
		id /= 10
	}
	return string(digits)
}

func TestDefaultDatabaseIsGotailDb(t *testing.T) {
	t.Chdir(t.TempDir())

	app, err := New(Config{SecretKey: testutil.SecretKey})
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

	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey})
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

func TestSiteChangeReachesAnotherInstance(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	shared := cache.NewMemory()
	ctx := context.Background()

	newApp := func() *App {
		t.Helper()
		app, err := New(Config{DB: db, Cache: shared, SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app
	}
	first, second := newApp(), newApp()

	site, home, err := first.SiteRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The second app now has its own cached answer.
	if _, root, err := second.SiteRoot(ctx); err != nil || root.ID != home.ID {
		t.Fatalf("second instance root err=%v, want page %d", err, home.ID)
	}

	// A write through a store belonging to neither app.
	store := page.NewStore(db).UseCache(shared)
	other := mkPage(t, store, home, "Other", "other")
	moved := *site
	moved.RootPageID = other.ID
	if err := store.UpdateSite(ctx, moved); err != nil {
		t.Fatal(err)
	}

	if _, root, err := second.SiteRoot(ctx); err != nil || root.ID != other.ID {
		t.Errorf("second instance root err=%v, want page %d: the shared counter did not reach it", err, other.ID)
	}
}

func TestRenderedPageIsCachedAcrossInstances(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	db := testutil.NewMemoryDB(t)
	shared := cache.NewMemory()
	ctx := context.Background()

	newApp := func() *App {
		t.Helper()
		app, err := New(Config{DB: db, Cache: shared, SecretKey: testutil.SecretKey, SiteName: "Cache"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app
	}
	first, second := newApp(), newApp()

	store := page.NewStore(db).UseCache(shared)
	_, home, err := first.SiteRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := mkPage(t, store, home, "Other", "other")
	path := "/" + other.Slug

	serve := func() (int, string) {
		w := httptest.NewRecorder()
		second.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code, w.Body.String()
	}

	code, body := serve()
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, code)
	}
	rendered := shared.Size()
	if rendered == 0 {
		t.Fatal("the rendered page was not cached")
	}

	code, again := serve()
	if code != http.StatusOK || again != body {
		t.Fatalf("GET %s = %d %q, want the cached body", path, code, again)
	}
	if shared.Size() != rendered {
		t.Errorf("the second request stored %d entries, want the %d already there", shared.Size(), rendered)
	}

	if err := db.Model(&page.BasePage{}).Where("id = ?", other.ID).Update("title", "Renamed").Error; err != nil {
		t.Fatal(err)
	}
	if code, _ = serve(); code != http.StatusOK {
		t.Fatalf("GET %s after the edit = %d, want 200", path, code)
	}
	if shared.Size() <= rendered {
		t.Error("a page edit did not make the page be rendered again")
	}
}

// failingLogin posts a wrong password and returns the status and body.
func failingLogin(t *testing.T, app *App, email string) (int, string) {
	t.Helper()
	body := `{"email":"` + email + `","password":"wrong"}`
	req := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestDisableLoginRateLimitTurnedOff(t *testing.T) {
	app, err := New(Config{
		DB:                    testutil.NewMemoryDB(t),
		SecretKey:             testutil.SecretKey,
		DisableLoginRateLimit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	for i := 0; i < 20; i++ {
		code, body := failingLogin(t, app, "someone@test.dev")
		if code == http.StatusTooManyRequests {
			t.Fatalf("attempt %d was throttled with the rate limit disabled: %s", i+1, body)
		}
		if code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d %s, want 401", i+1, code, body)
		}
	}
}

func TestFailedSignInsAreAuditedWithThrottlingOff(t *testing.T) {
	app, err := New(Config{
		DB:                    testutil.NewMemoryDB(t),
		SecretKey:             testutil.SecretKey,
		DisableLoginRateLimit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if code, body := failingLogin(t, app, "someone@test.dev"); code != http.StatusUnauthorized {
		t.Fatalf("login: %d %s", code, body)
	}

	var count int64
	if err := app.DB().Table("audit_log").
		Where("action = ?", "login.failed").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Error("a failed sign-in was not recorded with throttling off")
	}
}

func TestDefaultLoginLimit(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	if got := app.Config().LoginRateLimitMax; got != admin.LoginRateLimitMax {
		t.Errorf("Config().LoginRateLimitMax = %d with nothing set, want the admin default %d", got, admin.LoginRateLimitMax)
	}
}

func TestConfigCarriesTheLoginLimit(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, LoginRateLimitMax: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if got := app.Config().LoginRateLimitMax; got != 1 {
		t.Errorf("Config().LoginRateLimitMax = %d, want 1", got)
	}
	// One failure is free, and the next one starts the wait.
	if code, body := failingLogin(t, app, "someone@test.dev"); code != http.StatusUnauthorized {
		t.Fatalf("first failure: %d %s", code, body)
	}
	if code, body := failingLogin(t, app, "someone@test.dev"); code != http.StatusUnauthorized {
		t.Fatalf("the failure that crosses a limit of 1: %d %s, want 401", code, body)
	}
	if code, body := failingLogin(t, app, "someone@test.dev"); code != http.StatusTooManyRequests {
		t.Errorf("the request after a limit of 1: %d %s, want 429", code, body)
	}
}

func TestAdminExtensionRoute(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	app.RegisterAdminRoute("charts", rbac.Perm("charts:view"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	app.Setup()

	get := func(cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/admin/api/ext/charts/sales", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}

	if w := get(""); w.Code != http.StatusUnauthorized {
		t.Errorf("with no session: %d, want 401", w.Code)
	}
	if _, err := app.CreateSuperuser("ext@test.dev", "pw-ext", "Ext", "User"); err != nil {
		t.Fatal(err)
	}
	if w := get(signIn(t, app, "ext@test.dev", "pw-ext")); w.Code != http.StatusOK {
		t.Errorf("as a superuser: %d %s, want 200", w.Code, w.Body.String())
	}
}
