package cleancommit_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/cleancommit"
	"gotail.org/internal/testutil"
)

type message struct {
	ID   uint
	Name string
	On   string `gorm:"-"` // the step that has a mistake
}

func (m *message) mistake(step string) error {
	if m.On == step {
		var none *string
		m.Name = *none
	}
	return nil
}

func (m *message) BeforeSave(*gorm.DB) error   { return m.mistake("before a save") }
func (m *message) AfterCreate(*gorm.DB) error  { return m.mistake("after it was made") }
func (m *message) AfterUpdate(*gorm.DB) error  { return m.mistake("after a change") }
func (m *message) BeforeDelete(*gorm.DB) error { return m.mistake("before it is deleted") }

// A method of the project panics in the middle of a save. That one is lost, but others go on, and nothing is left open.
func TestASaveThatPanicsLeavesNoTransactionOpen(t *testing.T) {
	db := testutil.NewTestDB(t, &message{})
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(3)
	cleancommit.Use(db)
	cleancommit.Use(db) // two apps in one program
	first := message{Name: "Ada"}
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	for step, save := range map[string]func(m *message) error{
		"before a save":        func(m *message) error { return db.Create(m).Error },
		"after it was made":    func(m *message) error { return db.Create(m).Error },
		"after a change":       func(m *message) error { m.ID = first.ID; return db.Save(m).Error },
		"before it is deleted": func(m *message) error { m.ID = first.ID; return db.Delete(m).Error },
	} {
		for range 5 {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("%s: the panic is gone", step)
					}
				}()
				_ = save(&message{Name: "Bea", On: step})
			}()
		}
		if n := pool.Stats().InUse; n != 0 {
			t.Fatalf("%s: %d connections are still in use", step, n)
		}
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		if err := db.WithContext(ctx).Model(&first).Update("name", "Ada, "+step).Error; err != nil {
			t.Errorf("%s: the next save: %v", step, err)
		}
		stop()
	}
	var all []message
	if err := db.Find(&all).Error; err != nil || len(all) != 1 {
		t.Errorf("stored are %s, %v", fmt.Sprint(all), err)
	}
}
