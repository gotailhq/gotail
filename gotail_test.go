package gotail_test

import (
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
	"github.com/gotailhq/gotail/core/page"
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
	app.Engine().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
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
		app.Engine().ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA %s: %d %s", p, w.Code, w.Body.String())
		}
	}

	// Unauthenticated API access gets a JSON 401 (the SPA redirects to /login).
	w = httptest.NewRecorder()
	app.Engine().ServeHTTP(w, httptest.NewRequest("GET", "/admin/api/dashboard", nil))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("unauth api: %d %s", w.Code, w.Body.String())
	}

	// Sitemap and robots.
	w = httptest.NewRecorder()
	app.Engine().ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<urlset") {
		t.Fatalf("sitemap: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	app.Engine().ServeHTTP(w, httptest.NewRequest("GET", "/robots.txt", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "User-agent: *") {
		t.Fatalf("robots: %d %s", w.Code, w.Body.String())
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
