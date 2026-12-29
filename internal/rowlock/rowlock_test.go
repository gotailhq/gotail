package rowlock_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"gorm.io/gorm"

	"gotail.org/internal/rowlock"
	"gotail.org/internal/testutil"
)

type boat struct {
	ID   uint
	Name string
}

// PostgreSQL recommends ids that it makes itself. It then refuses every value for them, also the one that is there.
func TestARowWithAGeneratedIDCanBeLocked(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("only PostgreSQL has them")
	}
	if err := errors.Join(
		db.Exec("CREATE TABLE boats (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text)").Error,
		db.Exec("INSERT INTO boats (name) VALUES ('Anna')").Error,
		rowlock.ByID(db, &boat{}, 1, func(tx *gorm.DB) error {
			return tx.Model(&boat{}).Where("id = 1").Update("name", "Berta").Error
		}),
	); err != nil {
		t.Fatal(err)
	}
	var got boat
	if err := db.First(&got).Error; err != nil || got.Name != "Berta" {
		t.Errorf("the boat is %+v, %v", got, err)
	}
}

// A program may count something in a setting while somebody saves it. Neither waits for what the other one has.
func TestATableIsLockedWhileOthersWriteIntoIt(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite lets only one write at a time")
	}
	if err := errors.Join(db.AutoMigrate(&boat{}), db.Create(&boat{Name: "Anna"}).Error); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	var others sync.WaitGroup
	for range 4 {
		others.Go(func() {
			for ctx.Err() == nil {
				if err := db.Exec("UPDATE boats SET name = name || '.'").Error; err != nil {
					t.Error("somebody else: ", err)
				}
			}
		})
	}
	for range 100 {
		if err := rowlock.Table(db, &boat{}, func(tx *gorm.DB) error { return tx.Exec("UPDATE boats SET name = 'Berta'").Error }); err != nil {
			t.Error(err)
			break
		}
	}
	stop()
	others.Wait()
}
