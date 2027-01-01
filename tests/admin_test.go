package tests

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/frontend"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// needsTheAdmin is for tests that ask for the built files, which are not in the repository.
func needsTheAdmin(t *testing.T) {
	t.Helper()
	if _, err := frontend.Dist.Open("dist/index.html"); err != nil {
		t.Skip("npm run build in the folder frontend comes first")
	}
}

// Whatever answers there checks no session and no permission.
func TestAProjectCannotTakeARouteOfTheAdmin(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()
	for _, pattern := range []string{"GET /admin/api/me", "GET /admin/api/pages/{number}", "/admin/api/", "/admin/"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was taken", pattern)
				}
			}()
			app.Mux().HandleFunc(pattern, http.NotFound)
		}()
	}
}

func TestAdminExtensionRoute(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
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
	if _, err := newSuperuser(app, "ext@test.dev", "pw-extension", "Ext", "User"); err != nil {
		t.Fatal(err)
	}
	if w := get(signIn(t, app, "ext@test.dev", "pw-extension")); w.Code != http.StatusOK {
		t.Errorf("as a superuser: %d %s, want 200", w.Code, w.Body.String())
	}
}

var bundled, _ = filepath.Abs("../frontend/dist/assets") // before a test works in another folder

type webTestPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p webTestPage) ContentType() string { return "webtest.WebTestPage" }

func (p webTestPage) AllowedParentTypes() []string { return nil }

func (p webTestPage) AllowedChildTypes() []string { return nil }

func (p webTestPage) TemplatePath() string { return "home.html" }

// apiOnlyPage is the same page with no template.
type apiOnlyPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p apiOnlyPage) ContentType() string { return "webtest.APIOnlyPage" }

func (p apiOnlyPage) AllowedParentTypes() []string { return nil }

func (p apiOnlyPage) AllowedChildTypes() []string { return nil }

func (p apiOnlyPage) TemplatePath() string { return "" }

func TestSPAServingAndSiteFallback(t *testing.T) {
	needsTheAdmin(t)
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{})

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

	app, err := gotail.New(gotail.Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Web Test", MediaDir: t.TempDir()})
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

	for _, p := range []string{"/admin", "/admin/", "/admin/pages", "/admin/login"} {
		w := doGet(p)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("SPA fallback %s: %d %q", p, w.Code, w.Body.String())
		}
	}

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

	if site := regexp.MustCompile(`name="gotail-site" content="([^"]*)"`).FindStringSubmatch(shell.Body.String()); site == nil || site[1] != "Web Test" {
		t.Errorf("the shell does not carry the site name: %s", shell.Body.String())
	}

	// Under the build id an asset is immutable.
	entries, err := os.ReadDir(bundled)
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

	// Without the build id it is only revalidated.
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

	// The browser wants a script here, so the shell would only be a confusing answer.
	for _, p := range []string{"/admin/assets/deadbeef00/" + jsName, "/admin/assets/does-not-exist.js"} {
		if w := doGet(p); w.Code != http.StatusNotFound || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s = %d %v, want a 404 that is not kept", p, w.Code, w.Header())
		}
	}

	if cc := shell.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("shell cache-control = %q, want no-cache", cc)
	}

	w = doGet("/")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Fatalf("public page: %d %q", w.Code, w.Body.String())
	}
}

func TestAdminAssetsHaveTheirType(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{})
	shell := serveAdmin(app, "/admin").Body.String()
	script := regexp.MustCompile(`src="(/admin/assets/[0-9a-f]+/)index\.js"`).FindStringSubmatch(shell)
	if script == nil || !strings.Contains(shell, `href="`+script[1]+`index.css"`) {
		t.Fatalf("the shell does not load the script and the styles of one build:\n%s", shell)
	}
	for name, want := range map[string]string{
		"index.js":           "text/javascript",
		"shared-controls.js": "text/javascript", // loaded by the date and number fields
		"index.css":          "text/css",
		"gotail-logo.svg":    "image/svg+xml",
	} {
		w := serveAdmin(app, script[1]+name)
		if ct := w.Header().Get("Content-Type"); w.Code != http.StatusOK || !strings.HasPrefix(ct, want) {
			t.Errorf("%s: %d, type %q, want %s", name, w.Code, ct, want)
		}
	}
}

func TestAdminAssetsAreCompressed(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{})
	script := []byte(strings.Repeat("window.gotailAdmin.ready(function () {});\n", 50))
	app.RegisterAdminScript("dashboard.js", script)
	bundle, err := os.ReadFile(filepath.Join(bundled, "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, accepts string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept-Encoding", accepts)
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	for path, want := range map[string][]byte{"/admin/assets/index.js": bundle, "/admin/ext/dashboard.js": script} {
		for _, accepts := range []string{"gzip, deflate, br", "br;q=1.0, gzip;q=0.5"} {
			w := get(path, accepts)
			if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" || w.Body.Len() > len(want)/2 {
				t.Errorf("%s for %q: %d bytes of %d, %v", path, accepts, w.Body.Len(), len(want), w.Header())
				continue
			}
			gz, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(gz); err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s for %q does not unpack to the file: %v", path, accepts, err)
			}
		}
		for _, accepts := range []string{"", "br", "gzip;q=0"} {
			w := get(path, accepts)
			if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), want) {
				t.Errorf("%s for %q is not the plain file: %v", path, accepts, w.Header())
			}
		}
	}
	if w := get("/admin/favicon.ico", "gzip"); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/x-icon" {
		t.Errorf("favicon: %d %v", w.Code, w.Header())
	}
}

func TestAPIOnlyMode(t *testing.T) {
	needsTheAdmin(t)
	page.ResetPageTypes()
	// The default root path is cached process-wide: drop the one of an earlier test.
	page.UseDefaultStore(nil)
	streamfield.SetDefaultResolvers(streamfield.Resolvers{})
	page.RegisterPageType(&apiOnlyPage{})

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "style.css"), []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{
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

	if app.HasPublicSite() {
		t.Fatal("there is a public site with no template anywhere")
	}

	doc := media.Document{Title: "Price list", File: "prices.pdf"}
	if err := app.DB().Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	if html, err := (blocks.DocumentChooserBlock{DocumentID: doc.ID}).RenderPublic(context.Background()); err != nil || !strings.Contains(string(html), "Price list") {
		t.Errorf("a chosen document renders as %q, %v", html, err)
	}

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

	// The homepage still exists, with the URL it would have had.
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
	if got := home.URL(); got != "/" {
		t.Errorf("homepage URL() = %q, want /", got)
	}

	if w := doGet("/admin/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Errorf("the admin SPA is not served in API-only mode: %d", w.Code)
	}
	if w := doGet("/static/style.css"); w.Code != http.StatusOK || w.Body.String() != "body{color:red}" {
		t.Errorf("static files are not served in API-only mode: %d %q", w.Code, w.Body.String())
	}
}

func TestShellEscapesTheBrand(t *testing.T) {
	needsTheAdmin(t)
	page.ResetPageTypes()

	app, err := gotail.New(gotail.Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: `Bob's "Site" <b>`, MediaDir: t.TempDir(),
		AdminName: `"Bob" & Co`, AdminLogo: `https://cdn.example.com/bob.svg?a="b"`})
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
	for _, want := range []string{
		`name="gotail-site" content="Bob&#39;s &#34;Site&#34; &lt;b&gt;"`,
		`name="gotail-brand" content="&#34;Bob&#34; &amp; Co" data-logo="https://cdn.example.com/bob.svg?a=&#34;b&#34;"`,
		`<title>&#34;Bob&#34; &amp; Co</title>`,
		`<link rel="icon" href="https://cdn.example.com/bob.svg?a=&#34;b&#34;" />`,
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the shell lacks %s:\n%s", want, w.Body.String())
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "blob: https://cdn.example.com;") {
		t.Errorf("the policy blocks the logo: %s", csp)
	}
}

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

	app, err := gotail.New(gotail.Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Mixed", MediaDir: t.TempDir()})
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

	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HOME-PAGE") {
		t.Errorf("GET / = %d %q", w.Code, w.Body.String())
	}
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

func TestAdminScriptIsServedAndLoaded(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{})
	script := []byte("window.gotailAdmin.ready(function () { document.title = 'charts'; });\n")
	app.RegisterAdminScript("charts.js", script)
	app.RegisterAdminScript("dashboard.js", script) // the same bytes are one asset

	shell := serveAdmin(app, "/admin/").Body.String()
	url := adminScriptURL("charts.js", script)
	if n := strings.Count(shell, `src="`+url+`"`); n != 1 {
		t.Errorf("the shell carries the script %d times, want 1:\n%s", n, shell)
	}
	const bootstrap = "/admin/ext/gotail-bootstrap.js?v="
	if i, j := strings.Index(shell, bootstrap), strings.Index(shell, url); i < 0 || j < 0 || i > j {
		t.Errorf("the bootstrap is not the first script: bootstrap at %d, script at %d", i, j)
	}
	// The bootstrap has to be defined before the bundle runs.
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

func TestScriptsWithOneNameAreAllLoaded(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{Debug: true})
	for _, name := range []string{"blog/admin.js", "shop/admin.js", "admin.js"} {
		app.RegisterAdminScript(name, []byte("// "+name))
	}
	app.RegisterAdminStyle("admin.css", []byte("/* style */"))

	shell := serveAdmin(app, "/admin/").Body.String()
	for path, want := range map[string]string{
		"/admin/ext/admin.js":   "// blog/admin.js",
		"/admin/ext/admin-2.js": "// shop/admin.js",
		"/admin/ext/admin-3.js": "// admin.js",
		"/admin/ext/admin.css":  "/* style */",
	} {
		if got := serveAdmin(app, path).Body.String(); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
		if strings.Count(shell, `"`+path+`"`) != 1 {
			t.Errorf("the admin does not load %s once:\n%s", path, shell)
		}
	}
}

func TestAdminAssetsInDevelopment(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{Debug: true})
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

func TestAdminStyleAndConfigURLs(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{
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

func TestPublicFavicon(t *testing.T) {
	needsTheAdmin(t)
	page.ResetPageTypes()
	page.RegisterPageType(&apiOnlyPage{})

	staticDir := t.TempDir()
	app, err := gotail.New(gotail.Config{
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

type rope struct {
	ID        uint
	Name      string `json:"name"`
	DeletedAt gorm.DeletedAt
}

func (rope) TableName() string   { return "ropes" }
func (rope) DisplayName() string { return "Ropes" }

// tide has no text, so its list has no column.
type tide struct {
	ID     uint
	Metres float64 `json:"metres"`
}

func (tide) TableName() string   { return "tides" }
func (tide) DisplayName() string { return "Tides" }

func TestAProjectWithoutPages(t *testing.T) {
	snippet.RegisterSnippet(&rope{})
	snippet.RegisterSnippet(&tide{})
	defer snippet.ResetSnippets()
	page.ResetPageTypes()
	app := adminApp(t, gotail.Config{})
	if _, err := newSuperuser(app, "ada@test.dev", "pw-ada-123", "Ada", "Marsh"); err != nil {
		t.Fatal(err)
	}
	cookie := signIn(t, app, "ada@test.dev", "pw-ada-123")
	ask := func(method, path, body string) map[string]any {
		r := httptest.NewRequest(method, "/admin/api"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		var out map[string]any
		if w.Code >= 300 || (w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &out) != nil) {
			t.Errorf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return out
	}
	for _, name := range []string{"Hemp", "Sisal", "Steel"} {
		ask("POST", "/snippets/ropes", `{"name":"`+name+`"}`)
	}
	ask("POST", "/snippets/tides", `{"metres":"4.5"}`)
	if rows := fmt.Sprint(ask("GET", "/snippets/tides", "")["rows"]); rows != "[map[cells:[] id:1]]" {
		t.Errorf("the entries without a text are %s", rows)
	}
	ask("DELETE", "/snippets/tides/1", "")
	ask("PUT", "/snippets/ropes/1", `{"name":"Hemp, tarred"}`)
	ask("DELETE", "/snippets/ropes/2", "")

	var added []versioning.Revision // by an import that went wrong, and that somebody has deleted again
	var deleted []trash.Entry
	for i := range uint(2_500) {
		added = append(added, versioning.Revision{ContentType: "snippet:ropes", ObjectID: 1_000 + i, Data: versioning.Snapshot("{}"), CreatedBy: 1, CreatedAt: time.Now().Add(time.Second)})
		deleted = append(deleted, trash.Entry{Kind: "snippet:ropes", ObjectID: 1_000 + i, DeletedAt: time.Now().UTC()})
	}
	if err := errors.Join(app.DB().CreateInBatches(added, 500).Error, app.DB().CreateInBatches(deleted, 500).Error); err != nil {
		t.Fatal(err)
	}

	if me := ask("GET", "/me", ""); me["has_pages"] != false {
		t.Errorf("the admin does not hear that there are no pages: %v", me)
	}
	dashboard := ask("GET", "/dashboard", "")
	if dashboard["live_pages"] != nil || dashboard["edited"] != nil {
		t.Errorf("the dashboard has pages: %v", dashboard)
	}
	var edited []string
	for _, e := range dashboard["edited_entries"].([]any) {
		row := e.(map[string]any)
		edited = append(edited, fmt.Sprint(row["type_label"], " ", row["title"], " ", row["url"], " by ", row["edited_by"]))
	}
	if got, want := strings.Join(edited, "; "), "Ropes Hemp, tarred /snippets/ropes/1 by Ada Marsh; Ropes Steel /snippets/ropes/3 by Ada Marsh"; got != want {
		t.Errorf("edited last:\n%s, want\n%s", got, want)
	}
	if out := ask("GET", "/settings", ""); out["sites"] != false || out["redirects"] != false || out["groups"] != true {
		t.Errorf("settings: %v", out)
	}
	for _, raw := range ask("GET", "/roles", "")["roles"].([]any) {
		role := raw.(map[string]any)
		offered := 0
		for _, g := range ask("GET", fmt.Sprint("/roles/", role["name"]), "")["permissions"].(map[string]any)["groups"].([]any) {
			offered += len(g.(map[string]any)["permissions"].([]any))
		}
		if role["name"] == "admin" && role["permission_count"] != float64(offered) {
			t.Errorf("admins have %v permissions of %d", role["permission_count"], offered)
		}
	}
	form := ask("GET", "/roles/editor", "")["permissions"].(map[string]any)
	if shown := fmt.Sprint(form["groups"]); strings.Contains(shown, "page") || !strings.Contains(shown, "snippet:edit") {
		t.Errorf("the form of a group offers %s", shown)
	}
	if held := fmt.Sprint(form["selected"]); !strings.Contains(held, "page:edit") {
		t.Errorf("the group lost what it may do with pages: %s", held)
	}
}

// The trash bin is there when something can go there: pages, or a snippet that stays in its table when somebody deletes it.
func TestAProjectHasATrashBinWhenItHasAUseForIt(t *testing.T) {
	for name, c := range map[string]struct {
		cfg   gotail.Config
		types []any
		days  float64
	}{
		"plain snippets":              {gotail.Config{}, []any{&tide{}}, 0},
		"a snippet with a DeletedAt":  {gotail.Config{}, []any{&tide{}, &rope{}}, 30},
		"the same, and switched off":  {gotail.Config{DisableTrash: true}, []any{&tide{}, &rope{}}, 0},
		"pages":                       {gotail.Config{TrashRetentionDays: 7}, []any{&section{}, &tide{}}, 7},
		"nothing but the two of them": {gotail.Config{}, nil, 0}, // images and documents
	} {
		t.Run(name, func(t *testing.T) {
			page.ResetPageTypes()
			snippet.ResetSnippets()
			defer snippet.ResetSnippets()
			for _, one := range c.types {
				if s, ok := one.(snippet.SnippetInterface); ok {
					snippet.RegisterSnippet(s)
				} else {
					page.RegisterPageType(one.(page.PageInterface))
				}
			}
			app := adminApp(t, c.cfg)
			if _, err := newSuperuser(app, "ada@test.dev", "pw-ada-123", "Ada", "Marsh"); err != nil {
				t.Fatal(err)
			}
			env := &testEnv{app: app, cookie: signIn(t, app, "ada@test.dev", "pw-ada-123")}
			if me := env.must(t, "GET", "me", ""); me["trash_days"] != c.days {
				t.Errorf("the admin hears of %v days, want %v", me["trash_days"], c.days)
			}
			if out := env.must(t, "GET", "settings", ""); out["trash"] != (c.days > 0) {
				t.Errorf("the settings offer the trash bin: %v", out["trash"])
			}
			if w, _ := env.do(t, "GET", "/admin/api/trash", ""); (w.Code == http.StatusOK) != (c.days > 0) {
				t.Errorf("the trash bin answers %d", w.Code)
			}
			one, two := testutil.Stored(t, app.DB(), media.Image{Title: "One", Upload: onePixel(t)}), testutil.Stored(t, app.DB(), media.Image{Title: "Two", Upload: onePixel(t)})
			if got := found(t, app, "one two"); !slices.Equal(got, []string{"One", "Two"}) {
				t.Errorf("the search finds %q", got)
			}
			w, _ := env.do(t, "DELETE", fmt.Sprint("/admin/api/media/", one.ID), "")
			if want := map[bool]int{true: http.StatusOK, false: http.StatusNoContent}[c.days > 0]; w.Code != want {
				t.Errorf("deleting an image answers %d, want %d", w.Code, want)
			}
			var rows int64
			if err := errors.Join(app.DB().Delete(two).Error, app.DB().Unscoped().Model(&media.Image{}).Count(&rows).Error); err != nil || (rows == 2) != (c.days > 0) {
				t.Errorf("%d images are still in their table, %v", rows, err)
			}
			if got := found(t, app, "one two"); len(got) > 0 {
				t.Errorf("after they were deleted the search finds %q", got)
			}
			var kept int64
			if err := app.DB().Model(&media.FormerFile{}).Where("is_kept").Count(&kept).Error; err != nil || (kept == 2) != (c.days > 0) {
				t.Errorf("%d files are kept, %v", kept, err)
			}
			for _, img := range []*media.Image{one, two} {
				if there, err := mediaOf(app).Storage().Exists(t.Context(), img.File); there || err != nil {
					t.Errorf("the file of %s is still online, %v", img.Title, err)
				}
			}
		})
	}
}
