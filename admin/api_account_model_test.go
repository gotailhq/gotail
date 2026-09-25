package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/admin"
	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/i18n"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

// accountFixture is the project's own account model for this file: the account
// fields every goTail app has, plus two the project adds. JobTitle is a plain
// string (so the form requires it, like a page field); Timezone is *string (so
// it is optional). Base() is promoted from the embedded auth.User.
type accountFixture struct {
	auth.User
	JobTitle string  `json:"job_title" label:"Job title" help:"What they do here"`
	Timezone *string `json:"timezone"`
}

func (accountFixture) TableName() string { return "test_accounts" }

// newAccountEnv is newEnv built on the project's account model instead of the
// built-in one. The registration is process-wide, so it is undone when the test
// ends — the other tests in this package expect the built-in table.
func newAccountEnv(t *testing.T) *testEnv {
	t.Helper()
	auth.RegisterUserModel(&accountFixture{})
	t.Cleanup(auth.ResetUserModel)

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{}, &media.Document{},
		auth.UserPrototype(), &versioning.Revision{}, &author{}, &testDirectSnippet{},
		&testSiteSettings{}, &testIconSettings{}, &testNoIconSettings{}, &testDirectSettings{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	if err := audit.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}

	sessions := auth.NewStore(db, 0)
	enforcer := rbac.NewEnforcer()
	pages := page.NewStore(db)
	ms := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
	catalog := i18n.NewMessageCatalog(map[string]map[string]string{"en": {"admin.save": "Save"}})
	srv := admin.NewServer(db, sessions, enforcer, pages, ms, catalog, "Test Site", nil, nil)

	if _, err := pages.EnsureAbstractRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	adminUser, err := auth.CreateSuperuser(db, "admin@test.dev", "pw-admin", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := sessions.Create(adminUser.ID, adminUser.Email, true)
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{server: srv, db: db, sessions: sessions, enforcer: enforcer, media: ms, catalog: catalog, admin: tok}
}

// TestCustomAccountModelThroughAdmin drives the account screens over a project's
// own account model: the extra fields show up on the forms the API describes,
// round-trip through create and update, and land in the project's table.
func TestCustomAccountModelThroughAdmin(t *testing.T) {
	env := newAccountEnv(t)

	if !env.db.Migrator().HasTable("test_accounts") || env.db.Migrator().HasTable("users") {
		t.Fatalf("accounts should live in test_accounts only")
	}

	// The create form describes the base fields and the project's own.
	w, out := doJSON(t, env, "GET", "/admin/api/users/new", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /users/new: %d %v", w.Code, out)
	}
	job := fieldByName(t, out, "job_title")
	if job["label"] != "Job title" || job["kind"] != "text" || job["required"] != true {
		t.Errorf("job_title field = %v", job)
	}
	if job["help_text"] != "What they do here" {
		t.Errorf("job_title help = %v", job["help_text"])
	}
	timezone := fieldByName(t, out, "timezone")
	if timezone["kind"] != "text" || timezone["required"] == true {
		t.Errorf("timezone field = %v", timezone)
	}

	// A project field that is required is enforced on create.
	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "writer@test.dev", "password": "pw-writer", "first_name": "Wri", "last_name": "Ter",
		"role": rbac.RoleEditor, "is_active": "1",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST without the project's required field: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "writer@test.dev", "password": "pw-writer", "first_name": "Wri", "last_name": "Ter",
		"role": rbac.RoleEditor, "is_active": "1",
		"job_title": "Staff writer", "timezone": "Europe/Stockholm",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /users: %d %v", w.Code, out)
	}
	id := uint(out["id"].(float64))

	// The row is the project's model, with the project's fields filled in.
	stored, err := auth.NewUserStore(env.db).ByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	account, ok := stored.(*accountFixture)
	if !ok {
		t.Fatalf("stored account is %T", stored)
	}
	if account.JobTitle != "Staff writer" || account.Timezone == nil || *account.Timezone != "Europe/Stockholm" {
		t.Errorf("custom fields = %q %v", account.JobTitle, account.Timezone)
	}
	if account.Base().Role != rbac.RoleEditor || !account.Base().IsActive {
		t.Errorf("base fields = %+v", account.Base())
	}

	// The edit form reports the stored values, and the list sees the account.
	_, out = doJSON(t, env, "GET", fmt.Sprintf("/admin/api/users/%d", id), env.admin, nil)
	if job := fieldByName(t, out, "job_title"); job["value"] != "Staff writer" {
		t.Errorf("job_title value = %v", job["value"])
	}
	if tz := fieldByName(t, out, "timezone"); tz["value"] != "Europe/Stockholm" {
		t.Errorf("timezone value = %v", tz["value"])
	}
	_, out = doJSON(t, env, "GET", "/admin/api/users", env.admin, nil)
	listed := false
	for _, row := range out["users"].([]any) {
		if uint(row.(map[string]any)["id"].(float64)) == id {
			listed = true
			if row.(map[string]any)["email"] != "writer@test.dev" {
				t.Errorf("listed row = %v", row)
			}
		}
	}
	if !listed {
		t.Errorf("created account missing from the list: %v", out)
	}

	// An update writes the project's fields along with the base ones.
	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", id), env.admin, map[string]string{
		"email": "writer@test.dev", "first_name": "Wri", "last_name": "Ter", "role": rbac.RoleEditor,
		"is_active": "1", "job_title": "Editor", "timezone": "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /users: %d %v", w.Code, out)
	}
	stored, err = auth.NewUserStore(env.db).ByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	account = stored.(*accountFixture)
	if account.JobTitle != "Editor" {
		t.Errorf("job_title after update = %q", account.JobTitle)
	}
	if account.Timezone != nil && *account.Timezone != "" {
		t.Errorf("timezone after clearing = %v", *account.Timezone)
	}

	// Sign-in, the session and /me all read the project's table.
	w, out = doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "writer@test.dev", "password": "pw-writer"})
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %v", w.Code, out)
	}
	cookie := sessionCookie(t, w)
	_, out = doJSON(t, env, "GET", "/admin/api/me", cookie, nil)
	user := out["user"].(map[string]any)
	if user["email"] != "writer@test.dev" || user["first_name"] != "Wri" {
		t.Errorf("/me = %v", user)
	}
	// The group stored on the project's row still decides the permissions.
	if perms, ok := user["permissions"].([]any); !ok || len(perms) == 0 {
		t.Errorf("/me permissions = %v", user["permissions"])
	}

	// Deleting removes the project's row.
	if w, _ := doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/users/%d", id), env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE /users: %d", w.Code)
	}
	if _, err := auth.NewUserStore(env.db).ByID(context.Background(), id); err == nil {
		t.Error("deleted account still readable")
	}
}
