// Package testutil has shared test helpers, with SQLite databases that need no server.
package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/internal/changes"
	"gotail.org/internal/migrate"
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
	if err := os.WriteFile(dsn, src, 0o600); err != nil {
		t.Fatalf("copying the test schema: %v", err)
	}
	return open(t, dsn+"?_pragma=synchronous(0)") // no waiting for the disk
}

// Stored creates a row, and returns it as it is then.
func Stored[T any](t *testing.T, db *gorm.DB, row T) *T {
	t.Helper()
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return &row
}

// NewMemoryDB opens an empty in-memory SQLite database, closed with the test.
func NewMemoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	if server := os.Getenv(postgresServer); server != "" {
		return newPostgres(t, server, nil)
	}
	db := open(t, ":memory:")
	if pool, err := db.DB(); err == nil {
		pool.SetMaxOpenConns(1) // another connection would have a database of its own, an empty one
	}
	return db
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

// templates maps a set of models to its migrated database, as it is in a file.
var (
	templatesMu sync.Mutex
	templates   = map[string][]byte{}
)

// templateDB returns a migrated database, building it on first use. Without models it is an empty file.
func templateDB(models []any) ([]byte, error) {
	if len(models) == 0 {
		return nil, nil
	}
	key := modelsKey(models)

	templatesMu.Lock()
	defer templatesMu.Unlock()
	if data, ok := templates[key]; ok {
		return data, nil
	}

	dir, err := os.MkdirTemp("", "gotail-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "template.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	if err := build(db, models); err != nil {
		_ = closeDB(db)
		return nil, err
	}
	// Closed before reading: an open connection may not have written everything back yet.
	if err := closeDB(db); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	templates[key] = data
	return data, nil
}

// build makes the tables of the models, and the one that every change of a page needs.
func build(db *gorm.DB, models []any) error {
	if len(models) == 0 {
		return nil
	}
	if err := migrate.Tables(db, append(slices.Clone(models), &changes.Count{})...); err != nil {
		return err
	}
	return changes.Start(db)
}

// KeepForeignKeys does for SQLite what PostgreSQL always does.
func KeepForeignKeys(t *testing.T, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if db.Dialector.Name() == "sqlite" {
		pool.SetMaxOpenConns(1) // it is a matter of the connection
		if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
			t.Fatal(err)
		}
	}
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

// SetTimeZone gives the server another time zone during a test, which must not run in parallel.
func SetTimeZone(t *testing.T, name string, hours int) {
	t.Helper()
	old := time.Local
	time.Local = time.FixedZone(name, hours*3600)
	t.Cleanup(func() { time.Local = old })
}
