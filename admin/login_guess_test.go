package admin_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gotailhq/gotail/admin"
)

// tryLogin signs in from a browser that already has some cookies.
func tryLogin(env *testEnv, email, password string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	r.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, r)
	return w
}

func TestGuessesSentAtOnceAreAllCounted(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()
	var checked atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if tryLogin(env, "editor@test.dev", "wrong", nil).Code == http.StatusUnauthorized {
				checked.Add(1)
			}
		})
	}
	wg.Wait()
	// One more than the allowance: that failure is the one that starts the wait.
	if n := checked.Load(); n > admin.LoginRateLimitMax+1 {
		t.Errorf("%d of 40 passwords were checked, want at most %d", n, admin.LoginRateLimitMax+1)
	}
}

func TestStrangersCannotKeepTheOwnerWaiting(t *testing.T) {
	env := newEnv(t)
	env.server.StopLoginClock()
	w := tryLogin(env, "editor@test.dev", "pw-editor", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("sign in: %d", w.Code)
	}
	browser := w.Result().Cookies()

	for range admin.LoginRateLimitMax + 1 {
		tryLogin(env, "editor@test.dev", "wrong", nil)
		tryLogin(env, "admin@test.dev", "wrong", nil)
	}
	if code := tryLogin(env, "editor@test.dev", "pw-editor", nil).Code; code != http.StatusTooManyRequests {
		t.Fatalf("a new browser during the wait: %d, want 429", code)
	}
	if code := tryLogin(env, "editor@test.dev", "pw-editor", browser).Code; code != http.StatusOK {
		t.Errorf("the owner's own browser: %d, want 200", code)
	}
	if code := tryLogin(env, "admin@test.dev", "pw-admin", browser).Code; code != http.StatusTooManyRequests {
		t.Errorf("the browser is known for another account: %d, want 429", code)
	}

	forged := []*http.Cookie{}
	for _, c := range browser {
		forged = append(forged, &http.Cookie{Name: c.Name, Value: "x" + c.Value})
	}
	if code := tryLogin(env, "editor@test.dev", "pw-editor", forged).Code; code != http.StatusTooManyRequests {
		t.Errorf("a forged cookie: %d, want 429", code)
	}
	for range admin.LoginRateLimitMax + 1 {
		tryLogin(env, "editor@test.dev", "wrong", browser)
	}
	if code := tryLogin(env, "editor@test.dev", "pw-editor", browser).Code; code != http.StatusTooManyRequests {
		t.Errorf("guessing from the known browser: %d, want 429", code)
	}
}
