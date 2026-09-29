package gotail

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/internal/testutil"
)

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

// TestLoginRateLimitOnByDefault: the flag is the exception, so the default is
// still to throttle.
func TestLoginRateLimitOnByDefault(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	throttled := false
	for i := 0; i < 20 && !throttled; i++ {
		code, _ := failingLogin(t, app, "someone@test.dev")
		if code == http.StatusTooManyRequests {
			throttled = true
		}
	}
	if !throttled {
		t.Error("twenty failed sign-ins were never throttled")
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
