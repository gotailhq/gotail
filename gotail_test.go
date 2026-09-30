// Package gotail's own tests. They live in the package rather than in a gotail_test
// one so that a single file can cover the whole application surface: the embed of
// the admin bundle, the SPA serving, and the exported App API are all part of it,
// and keeping them together is what makes one place to look.
package gotail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// e2eTemplatePath is the template file served by e2ePage; it is written to
// a temp dir in TestMain.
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

	// Public site serves the auto-created homepage (child of the hidden root).
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("root: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "<title>Home</title>") {
		t.Errorf("root body = %s", w.Body.String())
	}

	// The admin SPA shell is served for /admin/* (client-side routing),
	// including the login screen.
	for _, p := range []string{"/admin/", "/admin/login"} {
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA %s: %d %s", p, w.Code, w.Body.String())
		}
	}

	// Unauthenticated API access gets a JSON 401 (the SPA redirects to /login).
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/admin/api/dashboard", nil))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("unauth api: %d %s", w.Code, w.Body.String())
	}

	// Sitemap and robots.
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

// TestRevisionLimit checks the revision cap: the default keeps fifty versions of
// an object, an explicit setting wins, and a negative one keeps everything.
func TestRevisionLimit(t *testing.T) {
	seed := func(t *testing.T, app *App, count int) {
		t.Helper()
		store := versioning.NewStore(app.DB())
		ctx := context.Background()
		for i := 0; i < count; i++ {
			if err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, ""); err != nil {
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

	// Unset: the default cap applies.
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

	// An explicit cap.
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

	// A negative cap keeps everything.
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

// TestAuditRetention checks the retention job: entries older than the window go,
// recent ones stay, and a negative setting keeps everything.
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

	// The default window (0 â†’ DefaultAuditRetentionDays).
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

	// An explicit window.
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

	// Negative keeps everything.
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

// TestDisableAuditConfig covers the wiring from Config to the admin server: with
// DisableAudit set, nothing is recorded, Settings offers no audit section and
// the audit API answers 404, while the rest of the admin keeps working. The
// table is still migrated, so turning auditing back on later needs no migration
// step (the admin-side switch itself is covered by admin's audit tests).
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

	// Sign in, both to get a session and because a sign-in is one of the events
	// recorded where it happens rather than by the middleware.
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
	if w := get("/admin/api/settings"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"show_audit":false`) {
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

// The app, the public site and the admin all cache the default site's root
// page, because it is the same answer for every request. These two tests pin
// down that a site edited in the admin is still picked up: a cache that
// survived a change would serve the wrong tree, which is worse than the query
// it saves.

// newCacheEnv builds an app with the e2e page type and returns it with the page
// the default site points at.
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
	// The default site points at the auto-created homepage, not at the abstract
	// root, so pages are created under that homepage for their URLs to resolve.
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

// mkPage creates and publishes a page, then reads it back the way a handler
// does: a page carries its URL base only once the Store has resolved the site
// for it.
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

	// Point the default site at the new page.
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = other.ID
	if err := store.UpdateSite(ctx, *site); err != nil {
		t.Fatal(err)
	}

	// The site's root is now the page itself, so it serves "/".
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

	// Re-point the site at the section: it now serves "/", and /section is no
	// longer a URL on this site, because the page is no longer under the site
	// root's subtree.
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

// TestSecretKeyIsRequired: a project with no secret does not start. It is the one
// configuration mistake that has to be loud, because an app that boots without a
// signing secret would only fail later, at the first thing that signs.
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

// TestSecretKeyShortIsWarnedNotRefused: a project already running with a short key
// keeps running â€” turning a security nudge into an outage would be worse than the
// short key. The warning goes through the logger the app is given, so it is caught
// where it is emitted.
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

// TestSecretKeyLongIsQuiet: nothing is logged when the key is what it should be,
// including at exactly the minimum â€” the boundary is the point of the check.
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

// captureDefaultLog points slog's default logger at buf, so a warning emitted
// during New can be read. It returns the function that puts the previous
// logger back.
func captureDefaultLog(buf *bytes.Buffer) func() {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	return func() { slog.SetDefault(prev) }
}

// TestMaintenanceLogFollowsDebug: what a maintenance pass did is extra output, so
// it is logged with Debug set and held back without it — the pass runs either
// way. The audit purge is the one to check, because it runs on the way to
// listening, before anything is served.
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

// TestSecurityHeaders: every response carries the headers that keep a browser
// from guessing about content type, framing or referrers â€” including the routes a
// project mounts itself, which is why they are applied to the handler rather than
// per route.
func TestSecurityHeaders(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	// A route of the project's own, to prove the headers reach past goTail's.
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
		// HSTS is HTTPS-only, and this app has no base URL.
		if hsts := w.Header().Get("Strict-Transport-Security"); hsts != "" {
			t.Errorf("%s: sent HSTS without an HTTPS base URL: %q", path, hsts)
		}
	}
}

// TestAdminContentSecurityPolicy: the admin refuses inline script, and nothing
// outside the admin is sent a policy — the public site renders a project's
// templates, so only the project can say what belongs in one.
func TestAdminContentSecurityPolicy(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	// The shell, a versioned asset, and a client-side route that falls back to
	// the shell: all three come from serveSPA, and all three need the policy.
	for _, path := range []string{"/admin/", "/admin/assets/index.js", "/admin/pages"} {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		csp := w.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Errorf("%s: no content security policy", path)
			continue
		}
		// The point of the policy: no source an injected <script> can use.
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

// TestSecurityHeadersHSTSOverHTTPS: HSTS is sent when the site is served over
// HTTPS, and only then â€” pinning a browser to a scheme the deployment is not
// using would lock visitors out.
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

// The admin's search box is only as good as the index behind it, and the index is
// only as good as what keeps it current. These cover that wiring at the level it
// lives at â€” the application, not the admin: pages are indexed by the page store's
// own hooks, so a page saved anywhere at all is findable, and a start over content
// that predates search fills the index in.

// searchEnv is an app with an admin account signed in and the admin's API
// reachable, plus the cookie that signs it in.
type searchEnv struct {
	app    *App
	cookie string
}

func newSearchEnv(t *testing.T) *searchEnv {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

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

// TestPageSavesReachTheSearchIndex covers the write path end to end: create,
// edit, unpublish and delete a page through the admin's API, and watch the index
// follow each one â€” including an unpublished page, which is indexed and marked as
// a draft rather than dropped.
func TestPageSavesReachTheSearchIndex(t *testing.T) {
	env := newSearchEnv(t)

	w, out := env.do(t, "POST", "/admin/api/pages", `{"parent":"1","content_type":"e2e.E2EPage","title":"Invoice notes","slug":"invoice-notes","body":"march paperwork"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	id := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// Created and unpublished: findable, and it says it is a draft.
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

	// A publish rewrites the row, so the result now says it is live.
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

	// Editing the body replaces the indexed text rather than adding to it.
	w, _ = env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"a completely different subject"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "paperwork", "Invoice notes") {
		t.Error("the text a page no longer has still matches it")
	}
	if !env.has(t, "subject", "Invoice notes") {
		t.Error("an edited body was not indexed")
	}

	// Unpublishing keeps the page findable and marks it as a draft again.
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

	// Deleting takes it out of the index.
	if w, _ := env.do(t, "DELETE", "/admin/api/pages/"+id, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if titles := env.search(t, "subject"); len(titles) != 0 {
		t.Errorf("a deleted page is still findable: %v", titles)
	}
}

// TestPagesSavedOutsideTheAdminAreIndexed covers the reason pages need no
// indexing code in the admin: every page write goes through the page store, and
// the store runs hooks, so content written by the project's own code is indexed
// too â€” and a page taken offline is re-indexed as the draft it now is.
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

	// A page created by the project's own code, with the admin never involved.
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

	// Taking it offline again is mirrored too.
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

// TestChooserResolversAreInstalled covers the wiring behind a constrained
// chooser: mounting the public site installs the resolvers that answer what a
// reference points at, which is what lets the render check hold a stored id to
// the block's own rule. Without them a constrained chooser renders on trust.
func TestChooserResolversAreInstalled(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted
	page.RegisterPageType(&apiOnlyPage{}) // not templated: content with no URL
	defer streamfield.ResetDefaultResolvers()

	app, err := New(Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Choosers", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	ctx := context.Background()
	info := streamfield.PageInfoResolverFrom(ctx)
	if info == nil {
		t.Fatal("no page-info resolver: a constrained page chooser could not check anything")
	}
	if streamfield.DocumentTypeResolverFrom(ctx) == nil || streamfield.ImageTypeResolverFrom(ctx) == nil {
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

	// The resolver answers from the database, not from the page's own fields.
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

	// One chooser accepting one page type, registered once.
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

	// A published page of the accepted type renders its URL.
	out, err := render(livePage.ID)
	if err != nil || !strings.Contains(out, "href=") || !strings.Contains(out, "accepted") {
		t.Errorf("an accepted live page rendered %q, %v", out, err)
	}

	// A draft of the accepted type renders nothing: the editor meant to show a
	// page, and a draft shows nothing.
	if out, err := render(draftPage.ID); err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	// A published page of another type renders nothing either.
	if out, err := render(otherPage.ID); err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	// A reference that is not there at all is reported: the block refuses what
	// it does not allow, but it does not hide a broken reference.
	if _, err := render(9999); err == nil {
		t.Error("a missing page should be reported")
	}
}

// TestPublicSiteErrorPages covers the wiring behind styled 404/500 pages: the
// conventional file in the project wins, the site handler renders it with the
// site it resolved, and a project that has written none gets the page goTail
// ships.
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

	// t.Chdir restores the working directory when the test ends, which a bare
	// os.Chdir would only do on the paths that reach a deferred call.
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

	// The conventional file, with no configuration at all.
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

	// Nothing conventional anywhere: the page goTail ships, so a project without
	// error templates is not left with a bare line.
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

// fakeSearch is a search backend of a project's own: it records what it was asked
// to do and answers from memory, so a test can tell whether the app used it rather
// than the built-in one.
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

func (f *fakeSearch) Index(_ context.Context, contentType string, id uint, data map[string]interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indexed[contentType+"/"+itoa(id)] = str(data["body_text"])
	return nil
}

func (f *fakeSearch) Remove(_ context.Context, contentType string, id uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.indexed, contentType+"/"+itoa(id))
	return nil
}

func (f *fakeSearch) Search(_ context.Context, query string, _ search.SearchOptions) ([]search.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	return f.answered, nil
}

func (f *fakeSearch) RebuildIndex(context.Context) error {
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

// fakeStorage is a storage backend of a project's own: files are held in memory,
// and their public URLs point somewhere the backend decides rather than at the
// site's own /media path.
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

// TestCustomSearchBackendIsUsed: a project's own backend answers the search and
// does the indexing, and the built-in one is not built at all.
func TestCustomSearchBackendIsUsed(t *testing.T) {
	fake := newFakeSearch(search.SearchResult{ContentType: "e2e.E2EPage", ID: 9, Title: "From the backend"})
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if app.Search() != search.SearchBackend(fake) {
		t.Fatal("the app does not answer with the configured search backend")
	}
	if !fake.rebuilt {
		t.Error("Setup did not rebuild through the configured backend")
	}
	// Setup indexes the content that already exists — the site's home page — so the
	// backend is what the startup pass wrote to.
	before := fake.indexedCount()
	if before == 0 {
		t.Error("Setup indexed nothing through the configured backend")
	}

	// Indexing goes to the backend, not to a table of its own.
	if err := app.SearchIndexer().Index(context.Background(), search.Entry{
		Type: "e2e.E2EPage", ID: 9, Title: "From a page", Body: "the body text",
	}); err != nil {
		t.Fatal(err)
	}
	if fake.indexedCount() != before+1 || fake.indexed["e2e.E2EPage/9"] != "the body text" {
		t.Errorf("the backend holds %d entries (%v), want one more", fake.indexedCount(), fake.indexed)
	}

	// And a query reaches it.
	hits, err := app.Search().Search(context.Background(), "anything", search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.queries) != 1 || len(hits) != 1 || hits[0].Title != "From the backend" {
		t.Errorf("queries = %v, hits = %+v", fake.queries, hits)
	}
}

// TestCustomStorageBackendIsUsed: an upload is written through the configured
// backend, and the URL a record reports comes from that backend rather than from
// the site's own /media path.
func TestCustomStorageBackendIsUsed(t *testing.T) {
	storage := newFakeStorage()
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: storage})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		// The installed backend is process-wide, like the page defaults: put the
		// convention back for whatever runs next.
		media.UseDefaultStorage(nil)
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	// A record on its own asks the installed backend for its URL.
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

// TestMediaDirRootsTheDefaultStorage: with no Storage backend set, an upload is
// written to disk under Config.MediaDir and keeps the /media URL prefix. The
// custom-backend test above covers the other arm of Config.MediaStorage.
func TestMediaDirRootsTheDefaultStorage(t *testing.T) {
	dir := t.TempDir()
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		media.UseDefaultStorage(nil) // back to the convention for the next test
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

	// The URL spells out the stored path after /media/, and that path is where
	// the file has to be on disk: MediaDir plus it.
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

// uploadImage posts a small PNG through the admin API and returns the row's
// public URL.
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

// itoa keeps the fake backends' keys simple without pulling in fmt.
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

// str reads a string out of the data map the indexer hands a backend.
func str(v any) string {
	s, _ := v.(string)
	return s
}

// TestDefaultDatabaseIsGotailDb: with no DB passed the app opens SQLite at
// gotail.db in the working directory, migrates it, and closes it with the app.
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

// TestPassedDatabaseIsLeftOpen: the handle the project passes is migrated and used,
// and stays open when the app closes: it is the project's, and may be shared with
// models of its own.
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

// TestSiteChangeReachesAnotherInstance: two apps on one database with one shared
// cache. A site re-pointed through neither app's own store is served by both.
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
	// The second instance resolves it too, so it holds an answer of its own.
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

// TestRenderedPageIsCachedAcrossInstances: two apps on one database and one
// shared cache. A page is rendered once and reused, and editing it makes the next
// request render it again — through an instance that wrote nothing itself.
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

	// The page changes, so its key does: the next request renders it again.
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

// TestDisableLoginRateLimitTurnedOff: the config flag reaches the admin server,
// so a project that stops guessing in front of the application gets plain
// failures instead of a wait. Without it, the same sequence is throttled.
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

	// Twenty failures on the same account: many more than the allowance.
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

// TestFailedSignInsAreAuditedWithThrottlingOff: turning the delay off must not
// turn the record of what was attempted off with it.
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

// TestDefaultLoginLimit: with LoginRateLimitMax unset, New resolves it to the
// admin package's default, so Config() reports the number actually in force
// rather than the zero value.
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

// TestConfigCarriesTheLoginLimit: the number the project sets is the number the
// server uses.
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
	// max is how many failures are free; the one that crosses it is still
	// answered as a failure, and the throttle begins with the request after.
	// With 1, that is: one free failure, then the crossing one, then the wait.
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

// TestAdminExtensionRoute: a route the project or a library registers before
// Setup is mounted with the admin and answers behind its session check.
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
