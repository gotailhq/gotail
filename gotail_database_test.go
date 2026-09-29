package gotail

import (
	"os"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// TestDefaultDatabaseIsGotailDb: with no DB passed the app opens SQLite at
// gotail.db in the working directory, migrates it, and closes it with the app.
func TestDefaultDatabaseIsGotailDb(t *testing.T) {
	t.Chdir(t.TempDir())

	app, err := New(Config{SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("gotail.db"); err != nil {
		t.Fatalf("no gotail.db after New: %v", err)
	}
	if !app.DB().Migrator().HasTable(&page.BasePage{}) {
		t.Error("the default database was not migrated")
	}
	if err := app.Close(); err != nil {
		t.Errorf("closing the app: %v", err)
	}
}

// TestPassedDatabaseIsLeftOpen: the handle the project passes is migrated and used,
// and stays open when the app closes: it is the project's, and may be shared with
// models of its own.
func TestPassedDatabaseIsLeftOpen(t *testing.T) {
	db := testutil.NewMemoryDB(t)

	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasTable(&page.BasePage{}) {
		t.Error("the passed database was not migrated")
	}
	if err := app.Close(); err != nil {
		t.Fatalf("closing the app: %v", err)
	}
	if err := db.Exec("SELECT 1").Error; err != nil {
		t.Errorf("the passed database was closed with the app: %v", err)
	}
}
