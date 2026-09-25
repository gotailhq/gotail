package auth_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/internal/testutil"
)

func setup(t *testing.T) *gorm.DB {
	t.Helper()
	return testutil.NewTestDB(t, &auth.User{})
}

// sessionStore is a session store over a fresh database, the way the app builds
// one (gotail.New migrates the sessions table and hands the store its db).
func sessionStore(t *testing.T, ttl time.Duration) *auth.Store {
	t.Helper()
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return auth.NewStore(db, ttl)
}

func TestPasswordHashing(t *testing.T) {
	hash, err := auth.HashPassword("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.CheckPassword(hash, "s3cret") {
		t.Error("correct password rejected")
	}
	if auth.CheckPassword(hash, "wrong") {
		t.Error("wrong password accepted")
	}
}

func TestAuthenticate(t *testing.T) {
	db := setup(t)

	u, err := auth.CreateSuperuser(db, "admin@example.com", "pw123", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsSuperuser || u.ID == 0 {
		t.Fatalf("superuser = %+v", u)
	}

	got, err := auth.Authenticate(db, "admin@example.com", "pw123")
	if err != nil || got.ID != u.ID {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}
	if got.LastLoginAt == nil {
		t.Error("LastLoginAt not set")
	}

	if _, err := auth.Authenticate(db, "admin@example.com", "bad"); err != auth.ErrInvalidCredentials {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := auth.Authenticate(db, "nobody@example.com", "pw123"); err != auth.ErrInvalidCredentials {
		t.Errorf("unknown email: %v", err)
	}

	// Duplicate email rejected.
	if _, err := auth.CreateSuperuser(db, "admin@example.com", "x", "", ""); err == nil {
		t.Error("duplicate superuser should fail")
	}
}

func TestInactiveUser(t *testing.T) {
	db := setup(t)
	u, err := auth.CreateSuperuser(db, "off@example.com", "pw", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(u).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(db, "off@example.com", "pw"); err != auth.ErrInactiveUser {
		t.Errorf("inactive: %v", err)
	}
}

func TestSessionStore(t *testing.T) {
	store := sessionStore(t, time.Minute)

	token, err := store.Create(7, "a@b.co", true)
	if err != nil {
		t.Fatal(err)
	}
	sess, ok := store.Get(token)
	if !ok || sess.UserID != 7 || !sess.Superuser {
		t.Fatalf("session = %+v, %v", sess, ok)
	}

	if _, ok := store.Get("bogus"); ok {
		t.Error("unknown token should not resolve")
	}

	store.Destroy(token)
	if _, ok := store.Get(token); ok {
		t.Error("destroyed session should not resolve")
	}

	// Expired sessions are evicted.
	short := sessionStore(t, time.Millisecond)
	tok, _ := short.Create(1, "x@y.z", false)
	time.Sleep(5 * time.Millisecond)
	if _, ok := short.Get(tok); ok {
		t.Error("expired session should be evicted")
	}
}

// TestSessionSurvivesRestart: sessions are rows, not process memory, so a store
// built again over the same database — which is what restarting the server does —
// resolves the cookie the first one handed out.
func TestSessionSurvivesRestart(t *testing.T) {
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	before := auth.NewStore(db, time.Hour)
	token, err := before.Create(7, "a@b.co", true)
	if err != nil {
		t.Fatal(err)
	}

	after := auth.NewStore(db, time.Hour)
	sess, ok := after.Get(token)
	if !ok {
		t.Fatal("the session did not survive a new store over the same database")
	}
	if sess.UserID != 7 || sess.Email != "a@b.co" || !sess.Superuser {
		t.Errorf("session after restart = %+v", sess)
	}

	// And either side can end it: the row is the session.
	after.Destroy(token)
	if _, ok := before.Get(token); ok {
		t.Error("a session destroyed elsewhere still resolves")
	}
}

// TestSessionTokenIsStoredHashed: the cookie's token is never written down, so a
// copy of the database carries no session anyone can present.
func TestSessionTokenIsStoredHashed(t *testing.T) {
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db, time.Hour)
	token, err := store.Create(1, "a@b.co", false)
	if err != nil {
		t.Fatal(err)
	}

	var stored []string
	if err := db.Table("sessions").Pluck("token_hash", &stored).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 {
		t.Fatalf("stored rows = %d, want 1", len(stored))
	}
	if stored[0] == token {
		t.Error("the session token is stored as-is")
	}
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
	if stored[0] != want {
		t.Errorf("stored value = %q, want the token's SHA-256", stored[0])
	}
}

// TestSessionDestroyUser: ending an account's sessions ends all of them and
// nobody else's, which is what deactivating or deleting an account relies on.
func TestSessionDestroyUser(t *testing.T) {
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db, time.Hour)
	first, err := store.Create(7, "a@b.co", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(7, "a@b.co", false); err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(8, "c@d.co", false)
	if err != nil {
		t.Fatal(err)
	}

	if n := store.DestroyUser(7); n != 2 {
		t.Errorf("DestroyUser removed %d sessions, want 2", n)
	}
	if _, ok := store.Get(first); ok {
		t.Error("a destroyed account's session still resolves")
	}
	if _, ok := store.Get(other); !ok {
		t.Error("another account's session was ended")
	}
	if n := store.Count(); n != 1 {
		t.Errorf("live sessions = %d, want 1", n)
	}
}

// TestRememberedSessionKeepsItsOwnLifetime: "remember me" is a longer session,
// and using it slides it forward by its own lifetime — sliding it by the store's
// default would quietly turn a month into the rest of the day.
func TestRememberedSessionKeepsItsOwnLifetime(t *testing.T) {
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db, 0) // the ordinary lifetime: 12 hours
	ordinary, err := store.Create(1, "a@b.co", false)
	if err != nil {
		t.Fatal(err)
	}
	remembered, err := store.CreateRemembered(2, "b@c.co", false)
	if err != nil {
		t.Fatal(err)
	}

	shortLived, ok := store.Get(ordinary)
	if !ok {
		t.Fatal("the ordinary session did not resolve")
	}
	if d := time.Until(shortLived.ExpiresAt); d < 11*time.Hour || d > 13*time.Hour {
		t.Errorf("ordinary session lasts %v, want about 12h", d)
	}

	longLived, ok := store.Get(remembered)
	if !ok {
		t.Fatal("the remembered session did not resolve")
	}
	if d := time.Until(longLived.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("remembered session lasts %v, want about 30 days", d)
	}

	// A remembered session that is close to running out is slid forward by its
	// own lifetime, not by the store's default.
	if err := db.Table("sessions").Where("user_id = ?", 2).
		Update("expires_at", time.Now().Add(time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	slid, ok := store.Get(remembered)
	if !ok {
		t.Fatal("the near-expiry remembered session did not resolve")
	}
	if d := time.Until(slid.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("a remembered session was slid to %v, want about 30 days", d)
	}
}

// TestSessionPruneExpired: sessions that run out while nobody is looking are
// dropped at startup, and a live one is not touched.
func TestSessionPruneExpired(t *testing.T) {
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	stale := auth.NewStore(db, time.Millisecond)
	if _, err := stale.Create(1, "a@b.co", false); err != nil {
		t.Fatal(err)
	}
	live := auth.NewStore(db, time.Hour)
	liveToken, err := live.Create(2, "b@c.co", false)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(5 * time.Millisecond)
	n, err := live.PruneExpired()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("pruned %d sessions, want 1", n)
	}
	if _, ok := live.Get(liveToken); !ok {
		t.Error("a live session was pruned")
	}
}

func TestRequireAuthMiddleware(t *testing.T) {
	store := sessionStore(t, time.Hour)
	token, err := store.Create(1, "a@b.co", false)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /protected", auth.RequireAuth(store)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := auth.SessionFrom(r.Context())
		if sess == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"err":"no session in context"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"user_id":` + strconv.FormatUint(uint64(sess.UserID), 10) + `}`))
	})))

	// No cookie -> 401.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/protected", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("no cookie status = %d", w.Code)
	}

	// Valid cookie -> 200 with user id.
	req := httptest.NewRequest("GET", "/protected", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK {
		t.Errorf("valid cookie status = %d, body = %s", w2.Code, w2.Body.String())
	}
	if w2.Body.String() != `{"user_id":1}` {
		t.Errorf("body = %s", w2.Body.String())
	}
}
