package gotail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

type webTestPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p webTestPage) ContentType() string          { return "webtest.WebTestPage" }
func (p webTestPage) AllowedParentTypes() []string { return nil }
func (p webTestPage) AllowedChildTypes() []string  { return nil }

// TemplatePath points at a template file created by TestSPAServingAndSiteFallback.
func (p webTestPage) TemplatePath() string { return "home.html" }

// apiOnlyPage is the same page with no template: it is content the admin edits
// and the project's own code reads, and no URL renders it.
type apiOnlyPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p apiOnlyPage) ContentType() string          { return "webtest.APIOnlyPage" }
func (p apiOnlyPage) AllowedParentTypes() []string { return nil }
func (p apiOnlyPage) AllowedChildTypes() []string  { return nil }

// TemplatePath is empty: this type renders nothing, so a project that
// registers only types like this one is API-only.
func (p apiOnlyPage) TemplatePath() string { return "" }

// TestSPAServingAndSiteFallback verifies the single-binary serving model:
// /admin/* serves the embedded React SPA (index.html fallback for client
// routes, real assets for hashed files), and every other unmatched path
// falls through to public page serving.
func TestSPAServingAndSiteFallback(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{})

	// Public pages render from a template file relative to the working dir.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "home.html"), []byte("<html><body>HOME-PAGE {{.Body}}</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	app, err := New(Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Web Test", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	engine := app.Handler()

	doGet := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	// SPA shell: /admin and client-side routes all fall back to index.html.
	for _, p := range []string{"/admin", "/admin/", "/admin/pages", "/admin/login"} {
		w := doGet(p)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA fallback %s: %d %q", p, w.Code, w.Body.String())
		}
	}

	// The shell points at a versioned build: its asset paths carry the id of the bundle.
	shell := doGet("/admin")
	const marker = "/admin/assets/"
	at := strings.Index(shell.Body.String(), marker)
	if at < 0 {
		t.Fatalf("the shell does not reference the bundle: %s", shell.Body.String())
	}
	buildID, _, ok := strings.Cut(shell.Body.String()[at+len(marker):], "/")
	if !ok || buildID == "" {
		t.Fatalf("the shell's asset path carries no build id: %s", shell.Body.String())
	}

	// The shell carries the site's name, because the sign-in screen is the one
	// screen that needs it before anyone has a session.
	if site := regexp.MustCompile(`name="gotail-site" content="([^"]*)"`).FindStringSubmatch(shell.Body.String()); site == nil || site[1] != "Web Test" {
		t.Errorf("the shell does not carry the site name: %s", shell.Body.String())
	}

	// An asset is served directly with its MIME type. Asked for under the build
	// id it is immutable; a chunk inherits the id from the entry that imports
	// it, so nothing has to be revalidated on a second visit.
	entries, err := webFS.ReadDir("frontend/dist/assets")
	if err != nil {
		t.Fatalf("embedded dist missing: %v (run `npm run build` in frontend/)", err)
	}
	var jsName string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			jsName = e.Name()
			break
		}
	}
	if jsName == "" {
		t.Fatal("no JS asset in embedded dist")
	}
	w := doGet("/admin/assets/" + buildID + "/" + jsName)
	if w.Code != http.StatusOK {
		t.Fatalf("asset %s: %d", jsName, w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("asset content-type = %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("versioned asset cache-control = %q, want immutable", cc)
	}
	if body := w.Body.Len(); body == 0 {
		t.Error("asset body is empty")
	}

	// The same file without the id is answered too — an image referenced by an
	// absolute path, or a tab left open across a deploy — but only revalidated:
	// that URL promises nothing about which build it means.
	w = doGet("/admin/assets/" + jsName)
	if w.Code != http.StatusOK {
		t.Fatalf("unversioned asset %s: %d", jsName, w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("unversioned asset cache-control = %q, want no-cache", cc)
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Error("unversioned asset has no ETag")
	}

	// Revalidating with the ETag answers 304 and no body.
	if etag != "" {
		req := httptest.NewRequest("GET", "/admin/assets/"+jsName, nil)
		req.Header.Set("If-None-Match", etag)
		w = httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusNotModified {
			t.Errorf("revalidation = %d, want 304", w.Code)
		}
		if w.Body.Len() != 0 {
			t.Errorf("304 carried %d bytes", w.Body.Len())
		}
	}

	// A build id that is no longer current still resolves: the file names are
	// stable, so a stale tab is answered rather than broken, and without an
	// immutability promise it cannot poison that URL for later.
	w = doGet("/admin/assets/deadbeef00/" + jsName)
	if w.Code != http.StatusOK {
		t.Errorf("an old build id = %d, want the current file", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Error("a stale build id was served as immutable")
	}

	// The shell itself is never cached: it is what points at the current build.
	if cc := shell.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("shell cache-control = %q, want no-cache", cc)
	}

	// Unknown asset under /admin falls back to index.html (client routing).
	w = doGet("/admin/assets/does-not-exist.js")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Fatalf("asset fallback: %d", w.Code)
	}

	// Public site: the homepage renders via the NoRoute delegation.
	w = doGet("/")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Fatalf("public page: %d %q", w.Code, w.Body.String())
	}
}

// TestAPIOnlyMode covers a project whose page types declare no template: no
// URL serves a page, so the framework mounts nothing that would claim one and
// the project's own routes answer instead. The admin, the stored files and the
// page tree are unaffected — a page still knows the URL it would have had.
func TestAPIOnlyMode(t *testing.T) {
	page.ResetPageTypes()
	// The page package caches the default site's root path for the whole process,
	// tagged with the site version; a new app with a new database does not drop it.
	// Without this reset the URL asserted below is computed against an earlier
	// test's cached root and comes out empty.
	page.ResetDefaults()
	page.RegisterPageType(&apiOnlyPage{})

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "style.css"), []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, err := New(Config{
		SecretKey: testutil.SecretKey,
		DB:        testutil.NewMemoryDB(t),
		SiteName:  "Headless",
		StaticDir: staticDir,
		MediaDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if !app.APIOnly() || app.HasPublicSite() {
		t.Fatalf("APIOnly() = %v, HasPublicSite() = %v with no template anywhere", app.APIOnly(), app.HasPublicSite())
	}

	// The project's own route owns the root path: nothing of the framework's
	// answers there, which is the whole point — no page catch-all, no sitemap.
	mux := app.Mux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	engine := app.Handler()
	doGet := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	if w := doGet("/api/health"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Errorf("the project's own route does not answer: %d %q", w.Code, w.Body.String())
	}
	for _, path := range []string{"/", "/sitemap.xml", "/robots.txt"} {
		if w := doGet(path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d in API-only mode, want 404 from the framework", path, w.Code)
		}
	}

	// The homepage still exists, under the default site, with the URL it would
	// have been served at — an API client that renders content itself needs it.
	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(context.Background())
	if err != nil {
		t.Fatalf("no default site in API-only mode: %v", err)
	}
	home, err := store.GetPage(context.Background(), site.RootPageID)
	if err != nil {
		t.Fatalf("the default site points at no page: %v", err)
	}
	if home.ContentType != "webtest.APIOnlyPage" {
		t.Errorf("homepage type = %q, want the registered API-only type", home.ContentType)
	}
	if got := home.GetURL(); got != "/" {
		t.Errorf("homepage GetURL() = %q, want /", got)
	}

	// The admin is still the admin, and stored files are still served.
	if w := doGet("/admin/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Errorf("the admin SPA is not served in API-only mode: %d", w.Code)
	}
	if w := doGet("/static/style.css"); w.Code != http.StatusOK || w.Body.String() != "body{color:red}" {
		t.Errorf("static files are not served in API-only mode: %d %q", w.Code, w.Body.String())
	}
}

// TestShellEscapesSiteName: the site's name is configuration and it lands in an
// attribute, so a name that contains markup must not become markup.
func TestShellEscapesSiteName(t *testing.T) {
	page.ResetPageTypes()

	app, err := New(Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: `Bob's "Site" <b>`, MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/admin", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("shell status = %d", w.Code)
	}
	const want = `name="gotail-site" content="Bob&#39;s &#34;Site&#34; &lt;b&gt;"`
	if !strings.Contains(w.Body.String(), want) {
		t.Errorf("the site name is not escaped into the shell:\n%s", w.Body.String())
	}
}

// TestTemplatePathlessServedPageIs404 covers the mixed case: a project that
// serves pages from one type, and registers another type that renders nothing.
// The site is mounted, and the template-less page is a plain 404 rather than
// the 500 an empty template path used to produce.
func TestTemplatePathlessServedPageIs404(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{})
	page.RegisterPageType(&apiOnlyPage{})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "home.html"), []byte("<html><body>HOME-PAGE</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	app, err := New(Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Mixed", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if !app.HasPublicSite() {
		t.Fatal("a templated type is registered, so the site must be mounted")
	}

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
	// The homepage was bootstrapped from the templated type, not from the
	// template-less one it was registered after.
	if home.ContentType != "webtest.WebTestPage" {
		t.Errorf("homepage type = %q, want the templated type", home.ContentType)
	}

	p := &apiOnlyPage{}
	p.Title, p.Slug = "Headless", "headless"
	if err := store.CreatePage(ctx, home, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/headless", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /headless = %d %q, want 404 (no template, not a server error)", w.Code, w.Body.String())
	}

	// A templated page under the same site still renders.
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Errorf("GET / = %d %q", w.Code, w.Body.String())
	}
}

// adminExtrasApp builds a started app whose admin shell can be served.
func adminExtrasApp(t *testing.T, cfg Config) *App {
	t.Helper()
	cfg.DB = testutil.NewMemoryDB(t)
	cfg.SecretKey = testutil.SecretKey
	cfg.MediaDir = t.TempDir()
	if cfg.SiteName == "" {
		cfg.SiteName = "Extras"
	}
	app, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()
	return app
}

// serveAdmin answers one request through the app's handler.
func serveAdmin(app *App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// adminScriptURL is where a script registered under name is served from.
func adminScriptURL(name string, script []byte) string {
	sum := sha256.Sum256(script)
	return "/admin/ext/" + name + "?v=" + hex.EncodeToString(sum[:8])
}

// adminStyleURL is the same for a style sheet.
func adminStyleURL(name string, style []byte) string {
	sum := sha256.Sum256(style)
	return "/admin/ext/" + name + "?v=" + hex.EncodeToString(sum[:8])
}

// TestAdminScriptIsServedAndLoaded: a script registered with the app is served
// from a URL carrying its hash and loaded by the admin shell, once, after the
// bootstrap that defines the API it registers against.
func TestAdminScriptIsServedAndLoaded(t *testing.T) {
	app := adminExtrasApp(t, Config{})
	script := []byte("window.gotailAdmin.ready(function () { document.title = 'charts'; });\n")
	app.RegisterAdminScript("charts.js", script)
	app.RegisterAdminScript("dashboard.js", script) // the same bytes are one asset

	shell := serveAdmin(app, "/admin/").Body.String()
	url := adminScriptURL("charts.js", script)
	if n := strings.Count(shell, `src="`+url+`"`); n != 1 {
		t.Errorf("the shell carries the script %d times, want 1:\n%s", n, shell)
	}
	bootstrap := adminScriptURL("gotail-bootstrap.js", []byte(adminBootstrap))
	if i, j := strings.Index(shell, bootstrap), strings.Index(shell, url); i < 0 || j < 0 || i > j {
		t.Errorf("the bootstrap is not the first script: bootstrap at %d, script at %d", i, j)
	}
	// The bundle's own tag is in the body, so everything the shell carries in
	// its head — the bootstrap included — is defined before the bundle runs.
	if i, j := strings.Index(shell, bootstrap), strings.Index(shell, "/admin/assets/"); i < 0 || j < 0 || i > j {
		t.Errorf("the bootstrap does not come before the bundle: bootstrap at %d, bundle at %d", i, j)
	}

	w := serveAdmin(app, url)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", url, w.Code)
	}
	if got := w.Body.Bytes(); string(got) != string(script) {
		t.Errorf("served %q, want %q", got, script)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("Content-Type = %q, want javascript", ct)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("Cache-Control = %q, want an immutable asset", cc)
	}
	if code := serveAdmin(app, "/admin/ext/0000000000000000.js").Code; code != http.StatusNotFound {
		t.Errorf("an unregistered script = %d, want 404", code)
	}
}

// TestAdminAssetsInDevelopment: with Debug the shell loads the names the assets were
// registered with, and they are revalidated instead of versioned.
func TestAdminAssetsInDevelopment(t *testing.T) {
	app := adminExtrasApp(t, Config{Debug: true})
	app.RegisterAdminScript("dashboard.js", []byte("window.gotailAdmin.ready(function () {});\n"))

	shell := serveAdmin(app, "/admin/").Body.String()
	if !strings.Contains(shell, `src="/admin/ext/dashboard.js"`) {
		t.Errorf("development does not load the registered name: %s", shell)
	}
	if !strings.Contains(shell, `src="/admin/assets/index.js"`) {
		t.Errorf("development does not keep the bundle's own URL: %s", shell)
	}

	w := serveAdmin(app, "/admin/ext/dashboard.js")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin/ext/dashboard.js = %d, want 200", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Errorf("Cache-Control = %q, want revalidation", cc)
	}
}

// TestAdminStyleAndConfigURLs: style sheets are served and linked, the URLs
// Config points at are loaded after the registered scripts, and an URL from
// another origin is allowed by the admin's policy.
func TestAdminStyleAndConfigURLs(t *testing.T) {
	app := adminExtrasApp(t, Config{
		AdminScripts: []string{"/my-admin/charts.js", "https://cdn.example.com/plot.js"},
		AdminStyles:  []string{"https://cdn.example.com/plot.css"},
	})
	style := []byte(".chart { height: 12rem }\n")
	app.RegisterAdminStyle("chart.css", style)

	w := serveAdmin(app, "/admin/")
	shell := w.Body.String()
	styleURL := adminStyleURL("chart.css", style)
	if !strings.Contains(shell, `href="`+styleURL+`"`) {
		t.Errorf("the shell does not link the registered style:\n%s", shell)
	}
	bootstrap, local, cdn := strings.Index(shell, "/admin/ext/"), strings.Index(shell, "/my-admin/charts.js"), strings.Index(shell, "https://cdn.example.com/plot.js")
	if bootstrap < 0 || local < 0 || cdn < 0 || !(bootstrap < local && local < cdn) {
		t.Errorf("load order is wrong: bootstrap %d, configured path %d, cdn %d", bootstrap, local, cdn)
	}

	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src '"+"self' https://cdn.example.com") {
		t.Errorf("the policy does not allow the configured script origin: %q", csp)
	}
	if !strings.Contains(csp, "style-src '"+"self' 'unsafe-inline' https://cdn.example.com") {
		t.Errorf("the policy does not allow the configured style origin: %q", csp)
	}
	if strings.Contains(csp, "/my-admin") {
		t.Errorf("a same-origin path needs no policy source of its own: %q", csp)
	}
}

// TestAdminTagsPrecedeTheBundle: the tags go before the bundle's own script tag
// even when something else mentions an asset path first.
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

// TestPublicFavicon: the icon a browser asks for on every site is answered from the
// static directory or the admin's own, rather than falling through the page and
// redirect lookups to a 404.
func TestPublicFavicon(t *testing.T) {
	page.ResetPageTypes()
	// A type that renders nothing: the icon is served for an API-only project too.
	page.RegisterPageType(&apiOnlyPage{})

	staticDir := t.TempDir()
	app, err := New(Config{
		SecretKey: testutil.SecretKey,
		DB:        testutil.NewMemoryDB(t),
		SiteName:  "Favicon",
		StaticDir: staticDir,
		MediaDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
		return w
	}

	w := get()
	if w.Code != http.StatusOK {
		t.Fatalf("GET /favicon.ico = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/") {
		t.Errorf("Content-Type = %q, want an image", ct)
	}
	if w.Body.Len() == 0 {
		t.Error("the icon is empty")
	}

	// The project's own icon wins.
	own := []byte("\x00\x00\x01\x00project icon")
	if err := os.WriteFile(filepath.Join(staticDir, "favicon.ico"), own, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.Body.String() != string(own) {
		t.Errorf("served %q, want the project's own icon", got.Body.String())
	}
}
