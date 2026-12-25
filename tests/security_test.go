package tests

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/media"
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
