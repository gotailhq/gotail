// Package testutil provides shared test helpers (unit tests
// for every core package). It uses a pure-Go SQLite driver so the full core
// library is testable without PostgreSQL; PostgreSQL-specific features
// (ltree operators, full-text search) are exercised separately.
package testutil

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// NewTestDB opens a fresh SQLite database in a temp dir with the given models
// migrated. The DB is closed when the test finishes. The schema is migrated once
// per set of models and copied per test.
func NewTestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	src, err := templateDB(models)
	if err != nil {
		t.Fatalf("building the test schema: %v", err)
	}
	dir := t.TempDir()
	dsn := filepath.Join(dir, "test.db")
	if err := copyFile(src, dsn); err != nil {
		t.Fatalf("copying the test schema: %v", err)
	}
	return open(t, dsn)
}

// NewMemoryDB opens a fresh in-memory SQLite database, closed with the test. It
// is for a test whose app migrates its own tables: there is nothing to copy, and
// a file is slower than it needs to be.
func NewMemoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	return open(t, ":memory:")
}

// open connects to a SQLite database and closes it with the test.
func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("opening test db: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// templates holds one migrated file per set of models, for this run.
var (
	templatesMu sync.Mutex
	templates   = map[string]string{}
)

// templateDB returns a migrated database holding exactly these models, building
// it on first use. Tests copy it, so one test's writes cannot reach another's.
func templateDB(models []any) (string, error) {
	if len(models) == 0 {
		f, err := os.CreateTemp("", "gotail-empty-*.db")
		if err != nil {
			return "", err
		}
		name := f.Name()
		_ = f.Close()
		return name, nil
	}
	key := modelsKey(models)

	templatesMu.Lock()
	defer templatesMu.Unlock()
	if path, ok := templates[key]; ok {
		return path, nil
	}

	dir, err := os.MkdirTemp("", "gotail-schema-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "template.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return "", err
	}
	if err := db.AutoMigrate(models...); err != nil {
		_ = closeDB(db)
		return "", err
	}
	// Closed before copying: a live connection may not have written everything
	// back yet, and the copy would be missing it.
	if err := closeDB(db); err != nil {
		return "", err
	}
	templates[key] = path
	return path, nil
}

func closeDB(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// modelsKey names a set of models, so the same list shares one template.
func modelsKey(models []any) string {
	parts := make([]string, 0, len(models))
	for _, m := range models {
		switch v := m.(type) {
		case interface{ TableName() string }:
			parts = append(parts, v.TableName())
		default:
			parts = append(parts, "?")
		}
	}
	return strings.Join(parts, ",")
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
