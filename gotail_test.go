package gotail_test

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/versioning"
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
func (p *e2ePage) GetBasePage() *page.BasePage { return &p.BasePage }

func (p e2ePage) TemplatePath() string { return e2eTemplatePath }

func TestAppEndToEnd(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{
		DatabaseURL: ":memory:",
		SiteName:    "E2E Site",
		SecretKey:   "test-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	app.SetupAdmin()
	app.SetupSite()
	app.SetupNoRoute()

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
	seed := func(t *testing.T, app *gotail.App, count int) {
		t.Helper()
		store := versioning.NewStore(app.DB())
		ctx := context.Background()
		for i := 0; i < count; i++ {
			if err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, ""); err != nil {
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

	// Unset: the default cap applies.
	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, app, gotail.DefaultRevisionMaxPerObject+10)
	app.PruneRevisions()
	if n := countRevisions(t, app); n != int64(gotail.DefaultRevisionMaxPerObject) {
		t.Errorf("the default cap kept %d revisions, want %d", n, gotail.DefaultRevisionMaxPerObject)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	// An explicit cap.
	app2, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", RevisionMaxPerObject: 5})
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
	app3, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", RevisionMaxPerObject: -1})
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

	// The default window (0 → DefaultAuditRetentionDays).
	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:"})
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
	app2, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", AuditRetentionDays: 30})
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
	app3, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", AuditRetentionDays: -1})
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
	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", SiteName: "Quiet", DisableAudit: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.SetupAdmin()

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
	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:"})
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

// The app, the public site and the admin all cache the default site's root
// page, because it is the same answer for every request. These two tests pin
// down that a site edited in the admin is still picked up: a cache that
// survived a change would serve the wrong tree, which is worse than the query
// it saves.

// newCacheEnv builds an app with the e2e page type and returns it with the page
// the default site points at.
func newCacheEnv(t *testing.T) (*gotail.App, *page.Store, *page.BasePage) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", SiteName: "Cache"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.SetupAdmin()
	app.SetupSite()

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
		t.Errorf("URL after re-pointing the default site = %q, want / — the "+
			"cached site was not invalidated", got)
	}
}

func TestServingReflectsSiteChange(t *testing.T) {
	app, store, home := newCacheEnv(t)
	app.SetupNoRoute()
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
