package testutil

import (
	"crypto/rand"
	"net/url"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/internal/migrate"
)

// postgresServer is the variable that makes the tests run on PostgreSQL instead of SQLite.
// It holds a URL such as postgres://postgres:secret@localhost:5432/postgres.
const postgresServer = "GOTAIL_TEST_POSTGRES"

// newPostgres gives a test a database of its own, dropped when the test ends.
func newPostgres(t *testing.T, server string, models []any) *gorm.DB {
	t.Helper()
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	admin := openPostgres(t, server)
	name := "gotail_test_" + strings.ToLower(rand.Text())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("creating a test database: %v", err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)").Error; err != nil {
			t.Errorf("dropping the test database: %v", err)
		}
		_ = closeDB(admin)
	})
	u.Path = "/" + name
	db := openPostgres(t, u.String())
	t.Cleanup(func() { _ = closeDB(db) })
	if err := migrate.Tables(db, models...); err != nil {
		t.Fatalf("building the test schema: %v", err)
	}
	return db
}

func openPostgres(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), QueryFields: true})
	if err != nil {
		t.Fatalf("opening the test server: %v", err)
	}
	return db
}
