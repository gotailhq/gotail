package tests

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/admin"
	"gotail.org/internal/testutil"
)

func TestSecretKeyIsRequired(t *testing.T) {
	for _, key := range []string{"", "   ", "\t\n"} {
		app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: key})
		if err == nil {
			app.Close()
			t.Errorf("a key of %q was accepted", key)
			continue
		}
		if !strings.Contains(err.Error(), "SecretKey") {
			t.Errorf("the error does not name the field: %v", err)
		}
		if !strings.Contains(err.Error(), "gotail secret") {
			t.Errorf("the error does not say where a key comes from: %v", err)
		}
	}
}

func TestSecretKeyShortIsWarnedNotRefused(t *testing.T) {
	var logged bytes.Buffer
	restore := captureDefaultLog(&logged)
	defer restore()

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: "short"})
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
	if !strings.Contains(logged.String(), "gotail secret") {
		t.Errorf("the warning does not say where a better one comes from: %q", logged.String())
	}
}

func TestSecretKeyLongIsQuiet(t *testing.T) {
	var logged bytes.Buffer
	restore := captureDefaultLog(&logged)
	defer restore()

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if logged.Len() != 0 {
		t.Errorf("a long key was warned about: %q", logged.String())
	}

	logged.Reset()
	exact, err := gotail.New(gotail.Config{
		DB:        testutil.NewMemoryDB(t),
		SecretKey: strings.Repeat("x", gotail.SecretKeyMinLength),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer exact.Close()
	if logged.Len() != 0 {
		t.Errorf("a key of exactly the minimum was warned about: %q", logged.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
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
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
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
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: cdnStorage{media.NewLocalBackend(t.TempDir())}})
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
	app, err := gotail.New(gotail.Config{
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

// failingLogin posts a wrong password and returns the status and body.
func failingLogin(t *testing.T, app *gotail.App, email string) (int, string) {
	t.Helper()
	body := `{"email":"` + email + `","password":"wrong"}`
	req := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestDisableLoginRateLimitTurnedOff(t *testing.T) {
	app, err := gotail.New(gotail.Config{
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
	app, err := gotail.New(gotail.Config{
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
	if err := app.DB().Table("gotail_audit_log").
		Where("action = ?", "login.failed").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Error("a failed sign-in was not recorded with throttling off")
	}
}

func TestDefaultLoginLimit(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	if got := app.Config().LoginRateLimitMax; got != admin.LoginRateLimitMax {
		t.Errorf("Config().LoginRateLimitMax = %d with nothing set, want the admin default %d", got, admin.LoginRateLimitMax)
	}
}

func TestConfigCarriesTheLoginLimit(t *testing.T) {
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, LoginRateLimitMax: 1})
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

func TestAdminWritesRefuseAnotherOrigin(t *testing.T) {
	env := newEnv(t)
	w, out := env.do(t, "POST", "/admin/api/pages", `{"parent":"1","content_type":"e2e.E2EPage","title":"Review me","slug":"review-me"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create draft: %d %s", w.Code, w.Body.String())
	}
	id := fmt.Sprint(int(out["id"].(float64)))
	publish := "/admin/api/pages/" + id + "/publish"
	request := func(method, path, origin, fetch string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.AddCookie(&http.Cookie{Name: "gotail_session", Value: env.cookie})
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if fetch != "" {
			r.Header.Set("Sec-Fetch-Site", fetch)
		}
		w := httptest.NewRecorder()
		env.app.Handler().ServeHTTP(w, r)
		return w
	}

	// A sibling subdomain is same-site, so the SameSite=Lax cookie goes with the form, but
	// it is another origin and must not publish.
	for _, origin := range []struct{ origin, fetch string }{
		{"https://editor.example.com", "same-site"},
		{"https://evil.example", "cross-site"},
	} {
		w := request("POST", publish, origin.origin, origin.fetch)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "another site") {
			t.Errorf("publish from %s: %d %q, want 403", origin.origin, w.Code, w.Body.String())
		}
	}
	if w, out := env.do(t, "GET", "/admin/api/pages/"+id, ""); w.Code != http.StatusOK {
		t.Fatalf("reading the page after cross-origin requests: %d %s", w.Code, w.Body.String())
	} else if p, _ := out["page"].(map[string]any); p["live"] == true {
		t.Fatalf("a cross-origin request published the page: %v", p)
	}
	if w, out := env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Review me","slug":"review-me","body":"hello"}`); w.Code != http.StatusOK {
		t.Fatalf("filling the draft: %d %v", w.Code, out)
	}
	if w := request("POST", publish, "http://example.com", "same-origin"); w.Code != http.StatusOK {
		t.Errorf("a same-origin publish: %d %s", w.Code, w.Body.String())
	}

	// Signing in from another origin must not set a session cookie.
	login := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin"}`))
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", "https://editor.example.com")
	login.Header.Set("Sec-Fetch-Site", "same-site")
	w = httptest.NewRecorder()
	env.app.Handler().ServeHTTP(w, login)
	if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
		t.Errorf("cross-origin sign-in: %d, cookies %v; want 403 and none", w.Code, w.Result().Cookies())
	}

	// A cross-origin logout is refused, so the session is still good.
	if w := request("POST", "/admin/api/logout", "https://editor.example.com", "same-site"); w.Code != http.StatusForbidden {
		t.Errorf("cross-origin logout: %d %s", w.Code, w.Body.String())
	}
	if w, _ := env.do(t, "GET", "/admin/api/me", ""); w.Code != http.StatusOK {
		t.Errorf("cross-origin logout ended the session: %d", w.Code)
	}
}

// A proxy may call the program by another name, or leave out the port. Browsers send Sec-Fetch-Site
// to https addresses alone, so only the addresses of the project tell where a request comes from.
func TestSigningInBehindAProxy(t *testing.T) {
	env := newEnv(t)
	first, err := env.app.Pages().FindDefaultSite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := env.app.Pages().CreateSite(t.Context(), &page.Site{Hostname: "sea.test", Port: 8081, RootPageID: first.RootPageID}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:8080", "https://main.test", http.StatusOK}, // Config.BaseURL
		{"127.0.0.1:8080", "http://main.test", http.StatusForbidden},
		{"127.0.0.1:8080", "https://editor.main.test", http.StatusForbidden},
		{"sea.test", "http://sea.test:8081", http.StatusBadRequest}, // it is known, but the browser would drop the cookie
		{"sea.test", "http://sea.test:9000", http.StatusForbidden},
	} {
		login := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin"}`))
		login.Host = c.host
		login.Header.Set("Content-Type", "application/json")
		login.Header.Set("Origin", c.origin)
		w := httptest.NewRecorder()
		env.app.Handler().ServeHTTP(w, login)
		if w.Code != c.want {
			t.Errorf("signing in at %s, which the proxy calls %s: %d %s, want %d", c.origin, c.host, w.Code, w.Body.String(), c.want)
		}
	}
}

func TestAdminAPIResponsesAreNotStored(t *testing.T) {
	env := newEnv(t)
	for _, path := range []string{"/admin/api/me", "/admin/api/pages", "/admin/api/users", "/admin/api/audit"} {
		w, _ := env.do(t, "GET", path, "")
		if w.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body.String())
			continue
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s: Cache-Control = %q, want no-store", path, got)
		}
	}
}
