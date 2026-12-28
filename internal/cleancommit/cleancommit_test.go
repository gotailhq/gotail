package cleancommit_test

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/internal/cleancommit"
)

type boat struct {
	ID   uint
	Name string
}

// Somebody reads for longer than a save waits. That save is lost, but all others go on.
func TestASaveThatHasWaitedTooLongDoesNotLockTheDatabase(t *testing.T) {
	for name, config := range map[string]gorm.Config{"as usual": {}, "with prepared statements": {PrepareStmt: true}} {
		t.Run(name, func(t *testing.T) {
			config.Logger = logger.Discard
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "boats.db")+"?_pragma=synchronous(0)&_pragma=busy_timeout(50)"), &config)
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			cleancommit.Use(db)
			if again, err := db.DB(); err != nil || again != pool {
				t.Errorf("the pool is %p, and was %p, %v", again, pool, err)
			}
			if err := db.AutoMigrate(&boat{}); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				db.Create(&boat{Name: "Anna"})
			}
			save := map[string]func() error{
				"in a transaction": func() error {
					return db.Transaction(func(tx *gorm.DB) error { return tx.Create(&boat{Name: "Berta"}).Error })
				},
				"alone": func() error { return db.Create(&boat{Name: "Berta"}).Error },
			}
			for how, save := range save {
				rows, err := db.Model(&boat{}).Rows()
				if err != nil || !rows.Next() {
					t.Fatal(err)
				}
				if err := save(); err == nil {
					t.Errorf("%s: a save did not have to wait for the reader", how)
				}
				_ = rows.Close()
				for range 5 { // on every connection of the pool
					if err := save(); err != nil {
						t.Errorf("%s: after the reader was done: %v", how, err)
					}
				}
			}
			var n int64
			if err := db.Model(&boat{}).Where("name = 'Berta'").Count(&n).Error; err != nil || n != 10 {
				t.Errorf("there are %d boats that were saved, want 10, %v", n, err)
			}
		})
	}
}
