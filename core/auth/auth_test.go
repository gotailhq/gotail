package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/gotailhq/gotails/core/auth"
	"github.com/gotailhq/gotails/internal/testutil"
)

func setup(t *testing.T) *gorm.DB {
	t.Helper()
	return testutil.NewTestDB(t, &auth.User{})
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
	store := auth.NewStore(time.Minute)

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
	short := auth.NewStore(time.Millisecond)
	tok, _ := short.Create(1, "x@y.z", false)
	time.Sleep(5 * time.Millisecond)
	if _, ok := short.Get(tok); ok {
		t.Error("expired session should be evicted")
	}
}

func TestRequireAuthMiddleware(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	store := auth.NewStore(time.Hour)
	token, err := store.Create(1, "a@b.co", false)
	if err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.Use(auth.RequireAuth(store))
	r.GET("/protected", func(c *gin.Context) {
		sess := auth.SessionFrom(c.Request.Context())
		if sess == nil {
			c.JSON(http.StatusInternalServerError, gin.H{"err": "no session in context"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"user_id": sess.UserID})
	})

	// No cookie -> 401.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/protected", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("no cookie status = %d", w.Code)
	}

	// Valid cookie -> 200 with user id.
	req := httptest.NewRequest("GET", "/protected", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK {
		t.Errorf("valid cookie status = %d, body = %s", w2.Code, w2.Body.String())
	}
	if w2.Body.String() != `{"user_id":1}` {
		t.Errorf("body = %s", w2.Body.String())
	}
}
