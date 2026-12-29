package cleancommit_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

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

func open(t *testing.T, waits string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "boats.db")+"?_pragma=synchronous(0)&_pragma=journal_mode(WAL)&_pragma=busy_timeout("+waits+")"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if pool, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = pool.Close() })
	}
	cleancommit.Use(db)
	if err := db.AutoMigrate(&boat{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func count(tx *gorm.DB) (n int64, err error) { return n, tx.Model(&boat{}).Count(&n).Error }

func TestATransactionThatReadsFirstWaitsForOthers(t *testing.T) {
	db := open(t, "5000")
	second := make(chan error, 1)
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := count(tx)
		go func() { second <- db.Create(&boat{Name: "Berta"}).Error }()
		time.Sleep(50 * time.Millisecond) // the other one saves now, or waits
		return errors.Join(err, tx.Create(&boat{Name: "Anna"}).Error)
	})
	if err := errors.Join(err, <-second); err != nil {
		t.Error(err)
	}
	if n, err := count(db); err != nil || n != 2 {
		t.Errorf("there are %d boats, want 2, %v", n, err)
	}
}

func TestATransactionThatOnlyReadsLocksNobodyOut(t *testing.T) {
	db := open(t, "50")
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := count(tx)
		return errors.Join(err, db.Create(&boat{Name: "Anna"}).Error)
	}, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Error(err)
	}
}

type passenger struct {
	ID   uint
	Name string
}

var elsewhere *gorm.DB

// BeforeCreate has a transaction already, the one that GORM begins for every save.
func (p *passenger) BeforeCreate(*gorm.DB) error { return elsewhere.Create(&boat{Name: p.Name}).Error }

func TestAHookMaySaveWithAnotherHandle(t *testing.T) {
	db := open(t, "50")
	elsewhere = db
	if err := errors.Join(db.AutoMigrate(&passenger{}), db.Create(&passenger{Name: "Anna"}).Error); err != nil {
		t.Error(err)
	}
	if n, err := count(db); err != nil || n != 1 {
		t.Errorf("the hook has saved %d boats, want 1, %v", n, err)
	}
}

// What has not become a transaction must not come back to the pool as half of one.
func TestATransactionThatHasWaitedTooLongLeavesNothingBehind(t *testing.T) {
	db := open(t, "50")
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := db.Transaction(func(tx *gorm.DB) error { return nil }); err == nil {
			t.Error("two transactions have begun to write")
		}
		return tx.Create(&boat{Name: "Anna"}).Error
	})
	if err != nil {
		t.Error(err)
	}
	for range 5 { // on every connection of the pool
		if err := db.Transaction(func(tx *gorm.DB) error { return tx.Create(&boat{Name: "Berta"}).Error }); err != nil {
			t.Error(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	if err := db.WithContext(ctx).Begin().Error; err != nil { // and nobody ends it
		t.Fatal(err)
	}
	cancel()
	time.Sleep(20 * time.Millisecond)
	if err := db.Create(&boat{Name: "Carla"}).Error; err != nil {
		t.Errorf("a request that is over keeps its transaction: %v", err)
	}
}
