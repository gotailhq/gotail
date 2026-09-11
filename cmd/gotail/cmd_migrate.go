package main

import (
	"fmt"
	"reflect"
	"time"

	"github.com/spf13/cobra"
	"gorm.io/gorm"

	"gotail"
	"gotail/core/auth"
	"gotail/core/media"
	"gotail/core/page"
	"gotail/core/search"
	"gotail/core/versioning"
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Apply or roll back schema migrations",
}

var (
	migrateUpCmd     = &cobra.Command{Use: "up", Short: "Run pending migrations", RunE: runMigrateUp}
	migrateDownCmd   = &cobra.Command{Use: "down", Short: "Roll back the last migration", RunE: runMigrateDown}
	migrateStatusCmd = &cobra.Command{Use: "status", Short: "Show migration status", RunE: runMigrateStatus}
)

// migrationRecord tracks one applied table migration. Model stores the Go
// type name of the migrated model (stable, no naming strategy needed).
type migrationRecord struct {
	ID        uint      `gorm:"primarykey"`
	Model     string    `gorm:"size:200;uniqueIndex"`
	AppliedAt time.Time
}

func (migrationRecord) TableName() string { return "schema_migrations" }

// coreModels are the framework tables migrated by the CLI. Application
// models (page types, snippets) are migrated by the application itself via
// gotail.New / its own migrations.
var coreModels = []any{
	&page.BasePage{},
	&media.Image{},
	&media.Rendition{},
	&auth.User{},
	&versioning.Revision{},
	&search.ContentIndex{},
}

func openAppDB(cmd *cobra.Command) (*gorm.DB, error) {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return nil, err
	}
	app, err := gotail.New(cfg)
	if err != nil {
		return nil, err
	}
	return app.DB(), nil
}

func closeDB(db *gorm.DB) {
	sqlDB, err := db.DB()
	if err == nil {
		_ = sqlDB.Close()
	}
}

// modelKey returns the Go type name of a model (e.g. "page.BasePage").
func modelKey(m any) string {
	t := reflect.TypeOf(m)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.PkgPath() + "." + t.Name()
}

// findModelIndex locates a model in coreModels by its key.
func findModelIndex(key string) int {
	for i, m := range coreModels {
		if modelKey(m) == key {
			return i
		}
	}
	return -1
}

func runMigrateUp(cmd *cobra.Command, args []string) error {
	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	if err := db.AutoMigrate(&migrationRecord{}); err != nil {
		return err
	}
	applied := appliedModels(db)
	for _, m := range coreModels {
		key := modelKey(m)
		if applied[key] {
			continue
		}
		if !db.Migrator().HasTable(m) {
			if err := db.AutoMigrate(m); err != nil {
				return fmt.Errorf("migrating %s: %w", key, err)
			}
		}
		if err := db.Create(&migrationRecord{Model: key, AppliedAt: time.Now()}).Error; err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "applied %s\n", key)
	}
	fmt.Fprintln(cmd.OutOrStdout(), "migrations up to date")
	return nil
}

func runMigrateDown(cmd *cobra.Command, args []string) error {
	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	var rec migrationRecord
	if err := db.Order("id DESC").First(&rec).Error; err != nil {
		return fmt.Errorf("no migrations to roll back")
	}
	idx := findModelIndex(rec.Model)
	if idx < 0 {
		return fmt.Errorf("unknown model %q in migration record", rec.Model)
	}
	if err := db.Migrator().DropTable(coreModels[idx]); err != nil {
		return fmt.Errorf("dropping %s: %w", rec.Model, err)
	}
	if err := db.Delete(&migrationRecord{}, rec.ID).Error; err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "rolled back %s\n", rec.Model)
	return nil
}

func runMigrateStatus(cmd *cobra.Command, args []string) error {
	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	var recs []migrationRecord
	_ = db.Order("id ASC").Find(&recs).Error
	appliedAt := make(map[string]time.Time, len(recs))
	for _, r := range recs {
		appliedAt[r.Model] = r.AppliedAt
	}
	for _, m := range coreModels {
		key := modelKey(m)
		status := "pending"
		if at, ok := appliedAt[key]; ok {
			status = "applied " + at.Format(time.RFC3339)
		} else if db.Migrator().HasTable(m) {
			status = "present (untracked)"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%-28s %s\n", key, status)
	}
	return nil
}

func appliedModels(db *gorm.DB) map[string]bool {
	var recs []migrationRecord
	_ = db.Find(&recs).Error
	out := make(map[string]bool, len(recs))
	for _, r := range recs {
		out[r.Model] = true
	}
	return out
}

func init() {
	migrateCmd.AddCommand(migrateUpCmd, migrateDownCmd, migrateStatusCmd)
	rootCmd.AddCommand(migrateCmd)
}
