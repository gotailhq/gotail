package gotail

import (
	"bytes"
	stdlog "log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// GORM logs a row that is not found as an error, which reads like a broken site.
func TestNothingIsLoggedWhenAllIsWell(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	var printed bytes.Buffer
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "site.db")), &gorm.Config{
		Logger: logger.New(stdlog.New(&printed, "", 0), logger.Config{LogLevel: logger.Warn}),
	})
	if err != nil {
		t.Fatal(err)
	}
	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey, BaseURL: "https://main.test"})
	if err != nil {
		t.Fatal(err)
	}
	app.Setup()
	u, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := app.sessions.Create(u.ID, u.Email, true)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		method, path, cookie, body string
		status                     int
	}{
		{"GET", "/", "", "", 200},
		{"GET", "/missing", "", "", 404},
		{"GET", "/admin/api/me", "an old session", "", 401},
		{"POST", "/admin/api/login", "", `{"email":"nobody@example.com","password":"x"}`, 401},
		{"POST", "/admin/api/pages", token, `{"content_type":"e2e.E2EPage","title":"News","slug":"news","parent":"2"}`, 201},
		{"POST", "/admin/api/sites", token, `{"hostname":"example.com","root_page":"3"}`, 201},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tc.cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}

	_ = app.Close()
	if conn, err := db.DB(); err == nil {
		_ = conn.Close()
	}
	if printed.Len() > 0 {
		t.Errorf("GORM logged:\n%s", &printed)
	}
}
