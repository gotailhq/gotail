package auth_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/internal/testutil"
)

func setup(t *testing.T) *gorm.DB {
	t.Helper()
	return testutil.NewTestDB(t, &auth.User{})
}

// accountFixture is a database with one account, and a session store.
type accountFixture struct {
	db    *gorm.DB
	store *auth.Store
	user  *auth.User
}

func newAccountFixture(t *testing.T, ttl time.Duration) *accountFixture {
	t.Helper()
	db := setup(t)
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("pw")
	if err != nil {
		t.Fatal(err)
	}
	u := auth.NewUser()
	b := u.Base()
	b.Email = "a@b.co"
	b.PasswordHash = hash
	b.IsActive = true
	if err := auth.NewUserStore(db).Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return &accountFixture{
		db:    db,
		store: auth.NewStore(db, testutil.SecretKey, ttl),
		user:  b,
	}
}

// second adds another active account and returns it.
func (f *accountFixture) second(t *testing.T, email string) *auth.User {
	t.Helper()
	hash, err := auth.HashPassword("pw")
	if err != nil {
		t.Fatal(err)
	}
	u := auth.NewUser()
	b := u.Base()
	b.Email = email
	b.PasswordHash = hash
	b.IsActive = true
	if err := auth.NewUserStore(f.db).Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return b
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

// Phones like to put a space behind a word.
func TestCreateSuperuserTidiesWhatWasTyped(t *testing.T) {
	u, err := auth.CreateSuperuser(setup(t), " Ada@Example.com ", "pw123", "Ada ", " Marsh ")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ada@example.com" || u.FirstName != "Ada" || u.LastName != "Marsh" {
		t.Errorf("%q, %q, %q", u.Email, u.FirstName, u.LastName)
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

	if _, err := auth.CreateSuperuser(db, "admin@example.com", "x", "", ""); err == nil {
		t.Error("duplicate superuser should fail")
	}
}

func TestSavingADeletedAccountDoesNotBringItBack(t *testing.T) {
	f := newAccountFixture(t, 0)
	users := auth.NewUserStore(f.db)
	if err := users.Delete(t.Context(), f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := users.Save(t.Context(), f.user); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("saving it: %v", err)
	}
	if n, err := users.Count(t.Context(), ""); n != 0 || err != nil {
		t.Errorf("there are %d accounts, %v", n, err)
	}
}

func TestInactiveUser(t *testing.T) {
	db := setup(t)
	u, err := auth.CreateSuperuser(db, "off@example.com", "pw", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(u).Updates(map[string]any{"is_active": false, "is_superuser": false}).Error; err == nil {
		t.Error("the last superuser can be locked out")
	}
	if _, err := auth.CreateSuperuser(db, "other@example.com", "pw", "", ""); err != nil {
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
	f := newAccountFixture(t, time.Minute)
	store := f.store

	token, err := store.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.Get(token)
	if err != nil || sess.UserID != f.user.ID {
		t.Fatalf("session = %+v, %v", sess, err)
	}

	if _, err := store.Get("bogus"); !errors.Is(err, auth.ErrNoSession) {
		t.Error("unknown token should not resolve")
	}

	store.Destroy(token)
	if _, err := store.Get(token); !errors.Is(err, auth.ErrNoSession) {
		t.Error("destroyed session should not resolve")
	}

	short := auth.NewStore(f.db, testutil.SecretKey, time.Millisecond)
	tok, _ := short.Create(f.user.ID, false)
	time.Sleep(5 * time.Millisecond)
	if _, err := short.Get(tok); !errors.Is(err, auth.ErrNoSession) {
		t.Error("expired session should be evicted")
	}
}

func TestSessionSurvivesADatabaseError(t *testing.T) {
	f := newAccountFixture(t, time.Minute)
	token, err := f.store.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Exec("ALTER TABLE gotail_users RENAME TO away").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(token); err == nil || errors.Is(err, auth.ErrNoSession) {
		t.Errorf("without the accounts, Get = %v, want the error of the database", err)
	}
	if _, err := auth.Authenticate(f.db, f.user.Email, "pw"); err == nil || errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("without the accounts, Authenticate = %v, want the error of the database", err)
	}
	if err := f.db.Exec("ALTER TABLE away RENAME TO gotail_users").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(token); err != nil {
		t.Errorf("a failed read of the account ended the session: %v", err)
	}
}

func TestSessionSurvivesRestart(t *testing.T) {
	f := newAccountFixture(t, time.Hour)
	before := f.store
	token, err := before.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	// A second store over the same database stands in for the restart.
	after := auth.NewStore(f.db, testutil.SecretKey, time.Hour)
	sess, err := after.Get(token)
	if err != nil {
		t.Fatal("the session did not survive a new store over the same database")
	}
	if sess.UserID != f.user.ID || sess.Email != f.user.Email {
		t.Errorf("session after restart = %+v", sess)
	}

	after.Destroy(token)
	if _, err := before.Get(token); !errors.Is(err, auth.ErrNoSession) {
		t.Error("a session destroyed elsewhere still resolves")
	}
}

func TestSessionTokenIsStoredHashed(t *testing.T) {
	f := newAccountFixture(t, time.Hour)
	token, err := f.store.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	var stored []string
	if err := f.db.Table("gotail_sessions").Pluck("token_hash", &stored).Error; err != nil {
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

func TestSessionDestroyUser(t *testing.T) {
	f := newAccountFixture(t, time.Hour)
	other := f.second(t, "c@d.co")

	first, err := f.store.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Create(f.user.ID, false); err != nil {
		t.Fatal(err)
	}
	unrelated, err := f.store.Create(other.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	if n := f.store.DestroyUser(f.user.ID); n != 2 {
		t.Errorf("DestroyUser removed %d sessions, want 2", n)
	}
	if _, err := f.store.Get(first); !errors.Is(err, auth.ErrNoSession) {
		t.Error("a destroyed account's session still resolves")
	}
	if _, err := f.store.Get(unrelated); err != nil {
		t.Error("another account's session was ended")
	}
}

func TestRememberedSessionKeepsItsOwnLifetime(t *testing.T) {
	f := newAccountFixture(t, 0) // the ordinary lifetime: 12 hours
	other := f.second(t, "b@c.co")
	store := f.store

	ordinary, err := store.Create(f.user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	remembered, err := store.Create(other.ID, true)
	if err != nil {
		t.Fatal(err)
	}

	shortLived, err := store.Get(ordinary)
	if err != nil {
		t.Fatal("the ordinary session did not resolve")
	}
	if d := time.Until(shortLived.ExpiresAt); d < 11*time.Hour || d > 13*time.Hour {
		t.Errorf("ordinary session lasts %v, want about 12h", d)
	}

	longLived, err := store.Get(remembered)
	if err != nil {
		t.Fatal("the remembered session did not resolve")
	}
	if d := time.Until(longLived.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("remembered session lasts %v, want about 30 days", d)
	}

	// Close to expiry, so that the next Get extends it.
	if err := f.db.Table("gotail_sessions").Where("user_id = ?", other.ID).
		Update("expires_at", time.Now().Add(time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	slid, err := store.Get(remembered)
	if err != nil {
		t.Fatal("the near-expiry remembered session did not resolve")
	}
	if d := time.Until(slid.ExpiresAt); d < 29*24*time.Hour {
		t.Errorf("a remembered session was slid to %v, want about 30 days", d)
	}
}

func TestSessionPruneExpired(t *testing.T) {
	f := newAccountFixture(t, time.Hour)
	other := f.second(t, "b@c.co")

	stale := auth.NewStore(f.db, testutil.SecretKey, time.Millisecond)
	if _, err := stale.Create(f.user.ID, false); err != nil {
		t.Fatal(err)
	}
	liveToken, err := f.store.Create(other.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(5 * time.Millisecond)
	n, err := f.store.PruneExpired(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("pruned %d sessions, want 1", n)
	}
	if _, err := f.store.Get(liveToken); err != nil {
		t.Error("a live session was pruned")
	}
}
