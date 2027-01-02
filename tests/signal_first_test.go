package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
)

// jotting is a plain table of the project, in which a signal writes something.
type jotting struct {
	ID   uint
	Text string
}

// BeforeSave comes before GORM begins its transaction and saves what a row leads to. So a signal may ask and save whatever it wants: on
// SQLite only one can write at a time, and with one connection it would wait for the very statement that waits for it.
func TestASignalComesBeforeAnythingIsLocked(t *testing.T) {
	for _, limit := range []int{0, 1} {
		t.Run(fmt.Sprint("limit ", limit), func(t *testing.T) {
			db := relationsProject(t)
			ok(t, db.AutoMigrate(&jotting{}, &endnote{}))
			ada := newClubber("ada@example.com")
			ok(t, db.Create(ada).Error)
			ok(t, db.Create(&[]essay{
				{BasePage: page.BasePage{Title: "One"}, ByID: &ada.ID, Notes: []endnote{{Text: "a"}}}, {BasePage: page.BasePage{Title: "Two"}},
			}).Error)
			n := 0
			hooks.BeforeSave(func(ctx context.Context, m any) error {
				n++
				return errors.Join(db.WithContext(ctx).Find(&[]jotting{}).Error, db.WithContext(ctx).Create(&jotting{Text: fmt.Sprintf("%T", m)}).Error)
			})
			t.Cleanup(hooks.Reset)
			pool, err := db.DB()
			ok(t, err)
			pool.SetMaxOpenConns(limit)
			defer pool.SetMaxOpenConns(0)
			read := func(db *gorm.DB) (e essay, err error) {
				return e, db.Preload("By").Preload("Notes").First(&e, "title = ?", "One").Error
			}
			picture := func() *media.Image {
				var file bytes.Buffer
				ok(t, png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3))))
				return &media.Image{Title: "Harbour", Upload: &file}
			}
			photo := picture()
			for _, step := range []struct {
				name string
				do   func(db *gorm.DB) error
			}{
				{"a page with its author and its notes", func(db *gorm.DB) error {
					e, err := read(db)
					e.Summary = "changed"
					return errors.Join(err, db.Save(&e).Error)
				}},
				{"a new page with an author", func(db *gorm.DB) error {
					return db.Create(&essay{BasePage: page.BasePage{Title: "Three"}, By: ada, Notes: []endnote{{Text: "b"}}}).Error
				}},
				{"an Update of a page in hand", func(db *gorm.DB) error {
					e, err := read(db)
					return errors.Join(err, db.Model(&e).Update("summary", "changed again").Error)
				}},
				{"an Update by a condition", func(db *gorm.DB) error {
					return db.Model(&essay{}).Where("title = ?", "Two").Update("summary", "new").Error
				}},
				{"an account with parrots", func(db *gorm.DB) error {
					bo := newClubber("bo@example.com")
					bo.Parrots = []parrot{{Name: "Max"}}
					return db.Create(bo).Error
				}},
				{"an account in hand", func(db *gorm.DB) error { ada.Parrots = []parrot{{Name: "Rex"}}; return db.Save(ada).Error }},
				{"a counter", func(db *gorm.DB) error {
					return db.Model(&clubber{}).Where("email = ?", ada.Email).Update("visits", gorm.Expr("visits + 1")).Error
				}},
				{"a picture", func(db *gorm.DB) error { return db.Create(photo).Error }},
				{"another file", func(db *gorm.DB) error { photo.Upload = picture().Upload; return db.Save(photo).Error }},
				{"a file by a condition", func(db *gorm.DB) error {
					return db.Model(&media.Image{}).Where("id = ?", photo.ID).Updates(map[string]any{"Upload": picture().Upload, "title": "Quay"}).Error
				}},
				{"a document", func(db *gorm.DB) error {
					return db.Create(&media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}).Error
				}},
			} {
				ctx, stop := context.WithTimeout(t.Context(), 15*time.Second) // or it would wait for ever
				n = 0
				start := time.Now()
				if err := step.do(db.WithContext(ctx)); err != nil || n != 1 || time.Since(start) > 3*time.Second {
					t.Errorf("%s: %v, %d signals, after %v", step.name, err, n, time.Since(start).Round(time.Millisecond))
				}
				stop()
			}
			var stored clubber
			if ok(t, db.Preload("Parrots").First(&stored, ada.ID).Error); stored.Visits != 1 || len(stored.Parrots) != 1 {
				t.Errorf("stored is %+v", stored)
			}
		})
	}
}

// What a signal has seen and changed counts, and when something fails after it, the row is as it was and can be saved once more.
func TestASaveThatFailsAfterItsSignalCanBeTriedAgain(t *testing.T) {
	db := relationsProject(t)
	ok(t, db.AutoMigrate(&endnote{}))
	hooks.BeforeSave(func(_ context.Context, e *essay) error { e.Summary = strings.TrimSpace(e.Summary); return nil })
	t.Cleanup(hooks.Reset)
	isBroken := true
	ok(t, db.Callback().Create().Before("gorm:create").Register("tests:broken", func(db *gorm.DB) {
		if isBroken && !strings.Contains(db.Statement.Table, "note") {
			_ = db.AddError(errors.New("broken"))
		}
	}))
	e := essay{BasePage: page.BasePage{Title: "One"}, Summary: " first "}
	bo := newClubber("bo@example.com")
	doc := media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}
	for range 2 {
		for name, row := range map[string]any{"a page": &e, "an account": bo, "a document": &doc} {
			if err := db.Create(row).Error; (err != nil) != isBroken {
				t.Errorf("%s: %v, and broken is %v", name, err, isBroken)
			}
		}
		if isBroken && (e.ID != 0 || e.Path != "" || bo.ID != 0 || bo.Password == "" || doc.ID != 0 || doc.Upload == nil || doc.File != "") {
			t.Errorf("after a failure in hand are %+v, %+v and %+v", e, bo, doc)
		}
		isBroken = false
	}
	var stored essay
	if ok(t, db.First(&stored, e.ID).Error); stored.Summary != "first" {
		t.Errorf("stored is %q", stored.Summary)
	}
	var found clubber
	ok(t, db.First(&found, "email = ?", "bo@example.com").Error)
	if !auth.CheckPassword(found.PasswordHash, "a long password") {
		t.Error("the password is another one")
	}
	if file, err := doc.Open(); err != nil {
		t.Error(err)
	} else {
		file.Close()
	}
}

// A Save of an account that is not there goes on with a Create, and is still one save for its signal.
func TestASaveOfANewAccountHasOneSignal(t *testing.T) {
	db := relationsProject(t)
	before, after := signals(t)
	u := newClubber("ada@example.com")
	u.ID = 7
	ok(t, db.Save(u).Error)
	if *before != 1 || *after != 1 {
		t.Errorf("%d and %d signals, want 1 of both", *before, *after)
	}
}
