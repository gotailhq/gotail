package auth_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/internal/testutil"
)

// projectAccount is a project's own account model.
type projectAccount struct {
	auth.User
	JobTitle string  `json:"job_title"`
	Timezone *string `json:"timezone"`
}

func (projectAccount) TableName() string { return "project_accounts" }

// registerAccountModel points the package at the project's model for one test.
func registerAccountModel(t *testing.T) {
	t.Helper()
	auth.RegisterUserModel(&projectAccount{})
	t.Cleanup(auth.ResetUserModel)
}

func TestCustomAccountModelRoundTrip(t *testing.T) {
	registerAccountModel(t)
	db := testutil.NewTestDB(t, auth.UserPrototype())

	if got := auth.UserTable(); got != "project_accounts" {
		t.Fatalf("UserTable = %q", got)
	}
	if _, ok := auth.NewUser().(*projectAccount); !ok {
		t.Fatalf("NewUser allocated %T", auth.NewUser())
	}

	created, err := auth.CreateSuperuser(db, "Owner@Example.com", "pw-owner", "Olive", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.Email != "owner@example.com" || !created.IsSuperuser {
		t.Fatalf("created = %+v", created)
	}

	store := auth.NewUserStore(db)
	u, err := store.ByEmail(context.Background(), "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	account, ok := u.(*projectAccount)
	if !ok {
		t.Fatalf("ByEmail returned %T, want the project's own model", u)
	}
	timezone := "Europe/Stockholm"
	account.JobTitle = "Maintainer"
	account.Timezone = &timezone
	if err := store.Save(context.Background(), account); err != nil {
		t.Fatal(err)
	}

	again, err := store.ByID(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := again.(*projectAccount)
	if got.JobTitle != "Maintainer" || got.Timezone == nil || *got.Timezone != "Europe/Stockholm" {
		t.Errorf("custom fields = %q %v", got.JobTitle, got.Timezone)
	}
	if got.Base().Email != "owner@example.com" || !got.Base().IsSuperuser {
		t.Errorf("base fields = %+v", got.Base())
	}
	if out, err := json.Marshal(got); err != nil || strings.Contains(string(out), got.PasswordHash) || !strings.Contains(string(out), `"email":"owner@example.com"`) {
		t.Errorf("as JSON the account is %s (%v), want no password hash", out, err)
	}

	signedIn, err := auth.Authenticate(db, "owner@example.com", "pw-owner")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if signedIn.ID != created.ID || signedIn.LastLoginAt == nil {
		t.Errorf("Authenticate = %+v", signedIn)
	}

	if n, err := auth.CountSuperusers(context.Background(), db); err != nil || n != 1 {
		t.Errorf("CountSuperusers = %d, %v", n, err)
	}

	list, total, err := store.Search(context.Background(), "OWNER olive", 5, 0)
	if err != nil || len(list) != 1 || total != 1 {
		t.Fatalf("Search = %d of %d rows, %v", len(list), total, err)
	}
	if _, ok := list[0].(*projectAccount); !ok {
		t.Fatalf("Search returned %T", list[0])
	}
	if list, total, err := store.Search(context.Background(), "olive nobody", 0, 0); err != nil || len(list) != 0 || total != 0 {
		t.Errorf("a word that no account has finds %d of %d, %v", len(list), total, err)
	}

	if db.Migrator().HasTable("gotail_users") {
		t.Error("the built-in users table was migrated alongside the project's model")
	}
}

func TestAccountModelRegistrationGuards(t *testing.T) {
	defer auth.ResetUserModel()

	shared := &sharedTableAccount{}
	if !panics(func() { auth.RegisterUserModel(shared) }) {
		t.Error("registering a custom model on the built-in table did not panic")
	}
	if !panics(func() { auth.RegisterUserModel(nil) }) {
		t.Error("registering a nil model did not panic")
	}

	// Registering the built-in model is allowed.
	auth.RegisterUserModel(&auth.User{})
	if auth.UserTable() != "gotail_users" {
		t.Errorf("UserTable = %q", auth.UserTable())
	}
}

// sharedTableAccount is a project model that failed to name its own table.
type sharedTableAccount struct{ auth.User }

func panics(fn func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	fn()
	return false
}
