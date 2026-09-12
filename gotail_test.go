package gotails_test

import (
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotailhq/gotails"
	"github.com/gotailhq/gotails/core/page"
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

	app, err := gotails.New(gotails.Config{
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

func TestCreateSuperuser(t *testing.T) {
	app, err := gotails.New(gotails.Config{DatabaseURL: ":memory:"})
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

	if _, err := app.CreateSuperuser("other@example.com", "pw", "O", "T"); !errors.Is(err, gotails.ErrSuperuserExists) {
		t.Fatalf("second create: %v (want ErrSuperuserExists)", err)
	}
}
