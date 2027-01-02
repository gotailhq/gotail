package tests

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
)

type note struct {
	ID   uint
	Text string
}

// On SQLite only one can write at a time, and on both databases whoever changes a page locks all of them. So a signal that saves something
// itself has to come before that.
func TestASignalMaySaveSomethingItself(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"gallery.html": ``, "section.html": ``}, &gallery{}, &section{})
	defer hooks.Reset()
	db := p.DB()
	if err := db.AutoMigrate(&note{}); err != nil {
		t.Fatal(err)
	}
	beside := 0 // the clock of Windows gives the same number several times
	// With the context of the signal and without, and a page as well.
	hooks.BeforeSave(func(ctx context.Context, g *gallery) error {
		if err := db.Create(&note{Text: "before " + g.Title}).Error; err != nil {
			return err
		}
		if g.MetaTitle == "" {
			g.MetaTitle = "About " + g.Title
		}
		beside++
		return db.WithContext(ctx).Create(&section{BasePage: page.BasePage{Title: "Beside " + g.Title, Slug: fmt.Sprint("beside-", beside)}}).Error
	})
	hooks.BeforeSave(func(ctx context.Context, u *auth.User) error {
		return db.WithContext(ctx).Create(&note{Text: "before " + u.FirstName}).Error
	})
	hooks.BeforeSave(func(ctx context.Context, d *media.Document) error {
		return db.WithContext(ctx).Create(&note{Text: "before " + d.Title}).Error
	})

	one, two := gallery{BasePage: page.BasePage{Title: "One"}}, gallery{BasePage: page.BasePage{Title: "Two", PublishedAt: new(time.Now())}}
	three, four := gallery{BasePage: page.BasePage{Title: "Three"}}, gallery{BasePage: page.BasePage{Title: "Four"}}
	ada := auth.User{Email: "ada@example.com", Password: "a long password", FirstName: "Ada"}
	menu := media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}
	for _, step := range []struct {
		name string
		do   func() *gorm.DB
		want []string
	}{
		{"Create", func() *gorm.DB { return db.Create(&one) }, []string{"One"}},
		{"Create online", func() *gorm.DB { return db.Create(&two) }, []string{"Two"}},
		{"Create a list", func() *gorm.DB { return db.Create([]*gallery{&three, &four}) }, []string{"Three", "Four"}},
		{"Save", func() *gorm.DB { one.Title, one.MetaTitle = "Uno", ""; return db.Save(&one) }, []string{"Uno"}},
		{"Save online", func() *gorm.DB { two.Title = "Due"; return db.Save(&two) }, []string{"Due"}},
		{"Save a list", func() *gorm.DB { three.Title, four.Title = "Tre", "Quattro"; return db.Save([]*gallery{&three, &four}) }, []string{"Tre", "Quattro"}},
		{"Update", func() *gorm.DB { return db.Model(&one).Update("title", "Ein") }, []string{"Ein"}},
		{"Update many", func() *gorm.DB {
			return db.Model(&gallery{}).Where("id IN ?", []uint{three.ID, four.ID}).Updates(map[string]any{"og_title": "Both", "meta_title": ""})
		}, []string{"Tre", "Quattro"}},
		{"Take it offline", func() *gorm.DB { return db.Model(&two).Update("published_at", nil) }, []string{"Due"}},
		{"Change a BasePage", func() *gorm.DB { return db.Model(&page.BasePage{}).Where("id = ?", one.ID).Update("title", "Eins") }, []string{"Eins"}},
		{"Save a revision", func() *gorm.DB { one.Title = "Jeden"; return db.Scopes(page.Revision()).Save(&one) }, []string{"Jeden"}},
		{"Create an account", func() *gorm.DB { return db.Create(&ada) }, []string{"Ada"}},
		{"Save an account", func() *gorm.DB { ada.FirstName = "Eve"; return db.Save(&ada) }, []string{"Eve"}},
		{"Update an account", func() *gorm.DB { return db.Model(&ada).Update("first_name", "Zoe") }, []string{"Zoe"}},
		{"Create a document", func() *gorm.DB { return db.Create(&menu) }, []string{"Menu"}},
	} {
		db.Exec("DELETE FROM notes")
		start := time.Now()
		if err := step.do().Error; err != nil {
			t.Errorf("%s: %v after %s", step.name, err, time.Since(start).Round(time.Millisecond))
			continue
		}
		var said []string
		if err := db.Model(&note{}).Order("id").Pluck("text", &said).Error; err != nil {
			t.Fatal(err)
		}
		want := slices.Clone(step.want)
		for i := range want {
			want[i] = "before " + want[i]
		}
		if !slices.Equal(said, want) {
			t.Errorf("%s: the signal said %q, want %q", step.name, said, want)
		}
	}
	// What the signal changes is stored, also when the statement is about other fields.
	for id, want := range map[uint]string{one.ID: "About Uno", three.ID: "About Tre", four.ID: "About Quattro"} {
		var g gallery
		if err := db.First(&g, id).Error; err != nil || g.MetaTitle != want {
			t.Errorf("page %d has the title %q for search engines (%v), want %q", id, g.MetaTitle, err, want)
		}
	}
}

type flyer struct {
	page.BasePage
	Text   *string `json:"text"`
	Copies int     `json:"copies"`
}

func (flyer) ContentType() string  { return "tests.Flyer" }
func (flyer) TemplatePath() string { return "" }

func TestASignalSeesAPageOnce(t *testing.T) {
	for name, connections := range map[string]int{"with many connections": 0, "with one": 1} {
		t.Run(name, func(t *testing.T) {
			p := newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{}, &flyer{})
			defer hooks.Reset()
			db := p.DB()
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			hooks.BeforeSave(func(_ context.Context, l *flyer) error {
				*l.Text += "!" // in place
				l.Copies++
				return nil
			})
			pool.SetMaxOpenConns(connections)
			defer pool.SetMaxOpenConns(0)
			one := flyer{BasePage: page.BasePage{Title: "One"}, Text: new("Fish")}
			expect := func(what string, done *gorm.DB, text string, copies int) {
				t.Helper()
				if done.Error != nil {
					t.Fatalf("%s: %v", what, done.Error)
				}
				var now flyer
				if err := db.First(&now, one.ID).Error; err != nil || *now.Text != text || now.Copies != copies {
					t.Errorf("%s: %q and %d are stored (%v), want %q and %d", what, *now.Text, now.Copies, err, text, copies)
				}
			}
			expect("Create", db.Create(&one), "Fish!", 1)
			expect("Save", db.Save(&one), "Fish!!", 2)
			expect("Update", db.Model(&one).Update("title", "Uno"), "Fish!!!", 3)
			expect("Update of the same field", db.Model(&one).Update("text", "Soup"), "Soup!", 4)
			expect("Update with a condition", db.Model(&flyer{}).Where("title = ?", "Uno").Updates(map[string]any{"copies": 10}), "Soup!!", 11)
			if err := db.Transaction(func(tx *gorm.DB) error {
				return tx.Model(&flyer{}).Where("id = ?", one.ID).Update("title", "Ein").Error
			}); err != nil {
				t.Fatal(err)
			}
			expect("Update in a transaction", db, "Soup!!!", 12)
		})
	}
}
