package auth_test

import (
	"context"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/internal/testutil"
)

// projectAccount is a project's own account model: the base fields plus the two
// the project adds. Base() is promoted from the embedded auth.User, so no method
// beyond TableName is needed to satisfy auth.UserModel.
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

	// Creating through the framework fills the base fields of the project's row.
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
	// The project writes its own fields through the model it registered.
	timezone := "Europe/Stockholm"
	account.JobTitle = "Maintainer"
	account.Timezone = &timezone
	if err := store.Save(context.Background(), account); err != nil {
		t.Fatal(err)
	}

	// And reads them back, with the base fields intact.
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

	// Sign-in reads the project's table too.
	signedIn, err := auth.Authenticate(db, "owner@example.com", "pw-owner")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if signedIn.ID != created.ID || signedIn.LastLoginAt == nil {
		t.Errorf("Authenticate = %+v", signedIn)
	}

	// Counting superusers (the first-admin guard) follows the registration.
	if n, err := auth.CountSuperusers(context.Background(), db); err != nil || n != 1 {
		t.Errorf("CountSuperusers = %d, %v", n, err)
	}

	// Listing allocates the project's model for every row.
	list, err := store.List(context.Background(), "email ASC")
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %d rows, %v", len(list), err)
	}
	if _, ok := list[0].(*projectAccount); !ok {
		t.Fatalf("List returned %T", list[0])
	}

	// The built-in table is never touched once a project registers a model.
	if db.Migrator().HasTable("users") {
		t.Error("the built-in users table was migrated alongside the project's model")
	}
}

func TestAccountModelRegistrationGuards(t *testing.T) {
	defer auth.ResetUserModel()

	// The built-in model's table is taken: two models sharing it would split the
	// same rows between them.
	shared := &sharedTableAccount{}
	if !panics(func() { auth.RegisterUserModel(shared) }) {
		t.Error("registering a custom model on the built-in table did not panic")
	}
	if !panics(func() { auth.RegisterUserModel(nil) }) {
		t.Error("registering a nil model did not panic")
	}

	// Registering the built-in model is fine, and leaves the framework as it was.
	auth.RegisterUserModel(&auth.User{})
	if auth.UserTable() != "users" {
		t.Errorf("UserTable = %q", auth.UserTable())
	}
}

// sharedTableAccount is a project model that failed to name its own table.
type sharedTableAccount struct{ auth.User }

// panics reports whether fn panicked.
func panics(fn func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	fn()
	return false
}
