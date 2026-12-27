package rowlock_test

import (
	"errors"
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
