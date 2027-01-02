package tests

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
)

type shipLog struct {
	ID   uint
	Text string
}

func (shipLog) TableName() string   { return "ship_logs" }
func (shipLog) DisplayName() string { return "Ship logs" }

type visitCount struct{ ID uint }

// A signal begins a transaction with its own ctx, reads something, and then writes. Meanwhile somebody else saves. SQLite refuses the write
// then, unless the transaction has taken its place at the beginning.
func TestATransactionInASignalWaitsForItsTurn(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&shipLog{})
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": "{{.Title}}"}, &section{})
	db := project.DB()
	ok(t, db.AutoMigrate(&visitCount{}))
	heard, others := 0, make(chan error, 10)
	overtake := func(ctx context.Context) error {
		heard++
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var n int64
			if err := tx.Model(&visitCount{}).Count(&n).Error; err != nil {
				return err
			}
			go func() { others <- db.Create(&visitCount{}).Error }()
			time.Sleep(100 * time.Millisecond)
			return tx.Create(&visitCount{}).Error
		})
	}
	t.Cleanup(hooks.Reset)
	hooks.AfterSave(func(ctx context.Context, _ *shipLog) error { return overtake(ctx) })
	hooks.AfterSave(func(ctx context.Context, _ *section) error { return overtake(ctx) })
	hooks.BeforeSave(func(ctx context.Context, _ *section) error { return overtake(ctx) })

	ok(t, db.Create(&shipLog{Text: "a snippet"}).Error)
	ok(t, db.Create(&section{BasePage: page.BasePage{Title: "A page"}}).Error)
	for range heard {
		ok(t, <-others)
	}
	var n int64
	if ok(t, db.Model(&visitCount{}).Count(&n).Error); heard != 3 || n != 6 {
		t.Errorf("%d signals have counted to %d, want 3 and 6", heard, n)
	}
}
