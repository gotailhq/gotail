// Package testutil provides shared test helpers (unit tests
// for every core package). It uses a pure-Go SQLite driver so the full core
// library is testable without PostgreSQL; PostgreSQL-specific features
// (ltree operators, full-text search) are exercised separately.
package testutil

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SecretKey is what tests hand gotail.Config.SecretKey. It lives here because the
// root package's tests are split across two packages — the package itself and its
// _test one — and both need a key now that an empty one is refused.
//
// It is a fixed string rather than a generated one on purpose: nothing signs with
// it yet, and a test that cannot be repeated from the same bytes is a worse test.
const SecretKey = "gotail-test-secret-key-that-is-long-enough"

// NewTestDB opens a fresh on-disk SQLite database in a temp dir and migrates
// the given models. The DB is closed when the test finishes.
func NewTestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "test.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("opening test db: %v", err)
	}
	if len(models) > 0 {
		if err := db.AutoMigrate(models...); err != nil {
			t.Fatalf("migrating test db: %v", err)
		}
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}
