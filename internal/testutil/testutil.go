// Package testutil has shared test helpers, with SQLite databases that need no server.
package testutil

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/internal/migrate"
)

// SecretKey is a gotail.Config.SecretKey for tests.
const SecretKey = "gotail-test-secret-key-that-is-long-enough"

// NewTestDB opens a fresh SQLite database with the given models migrated. The schema is
// built once per set of models and copied per test.
func NewTestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	if server := os.Getenv(postgresServer); server != "" {
		return newPostgres(t, server, models)
	}
	src, err := templateDB(models)
	if err != nil {
		t.Fatalf("building the test schema: %v", err)
	}
	dir := t.TempDir()
	dsn := filepath.Join(dir, "test.db")
	if err := copyFile(src, dsn); err != nil {
		t.Fatalf("copying the test schema: %v", err)
	}
	return open(t, dsn+"?_pragma=synchronous(0)") // no waiting for the disk
}

// NewMemoryDB opens an empty in-memory SQLite database, closed with the test.
func NewMemoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	if server := os.Getenv(postgresServer); server != "" {
		return newPostgres(t, server, nil)
	}
	return open(t, ":memory:")
}

func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:      logger.Default.LogMode(logger.Silent),
		QueryFields: true, // as in gotail.New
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

// templates maps a set of models to its migrated database file.
var (
	templatesMu sync.Mutex
	templates   = map[string]string{}
)

// templateDB returns the path of a migrated database, building it on first use.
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
	if err := migrate.Tables(db, models...); err != nil {
		_ = closeDB(db)
		return "", err
	}
	// Closed before copying: an open connection may not have written everything back yet.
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

func modelsKey(models []any) string {
	var key strings.Builder
	for _, m := range models {
		fmt.Fprintf(&key, "%p", reflect.TypeOf(m))
		if named, ok := m.(interface{ TableName() string }); ok {
			key.WriteString(named.TableName())
		}
		key.WriteByte(',')
	}
	return key.String()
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

// SetTimeZone gives the server another time zone during a test, which must not run in parallel.
func SetTimeZone(t *testing.T, name string, hours int) {
	t.Helper()
	old := time.Local
	time.Local = time.FixedZone(name, hours*3600)
	t.Cleanup(func() { time.Local = old })
}
