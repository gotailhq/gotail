package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/internal/logs"
)

func TestTwoPeopleSignUpAtTheSameTime(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	for round := range 15 {
		var both sync.WaitGroup
		for who := range 2 {
			both.Go(func() {
				u := auth.User{Email: fmt.Sprintf("r%d-%d@example.com", round, who), Password: "a long password", IsActive: true}
				if err := db.Create(&u).Error; err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
	}
}

// A signal may begin a goroutine with its context, which goes on when the signal is over.
func TestASignalComesAgainAfterAGoroutine(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	isOver, saved := make(chan bool), make(chan error, 1)
	var published []string
	hooks.BeforeSave(func(context.Context, *ware) error { <-isOver; return nil })
	hooks.AfterPublish(func(ctx context.Context, g *gallery) error {
		if published = append(published, g.Title); len(published) == 1 {
			go func() { saved <- db.WithContext(ctx).Create(&ware{Name: "From a goroutine"}).Error }()
			time.Sleep(50 * time.Millisecond) // until that waits for its own signal
		}
		return nil
	})
	g := gallery{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}}
	ok(t, db.Create(&g).Error)
	close(isOver)
	ok(t, <-saved)
	for _, title := range []string{"Two", "Three"} {
		ok(t, db.Model(&g).Update("published_at", nil).Error)
		ok(t, db.Model(&g).Updates(map[string]any{"title": title, "published_at": time.Now()}).Error)
	}
	if want := []string{"One", "Two", "Three"}; !slices.Equal(published, want) {
		t.Errorf("AfterPublish came for %q, want %q", published, want)
	}
}

func TestEverybodyHearsOfAChangeWhenTheVisitorHasLeft(t *testing.T) {
	p := shop(t, gotail.Config{})
	db := p.DB()
	wares := make([]ware, 450)
	for i := range wares {
		wares[i].Name = fmt.Sprint("Rope ", i)
	}
	ok(t, db.Create(&wares).Error)
	ctx, leave := context.WithCancel(t.Context())
	n := 0
	hooks.AfterSave(func(context.Context, *ware) error {
		if n++; n == 1 {
			leave()
		}
		return nil
	})
	ok(t, db.WithContext(ctx).Model(&ware{}).Where("stock = ?", 0).Updates(map[string]any{"stock": 1, "name": "Anchor"}).Error)
	if n != len(wares) {
		t.Errorf("%d signals came, want %d", n, len(wares))
	}
	var found []ware
	if ok(t, db.Scopes(search.For("anchor")).Find(&found).Error); len(found) != len(wares) {
		t.Errorf("the search finds %d, want %d", len(found), len(wares))
	}
}

// The log warns of a change that the search did not hear of, but not when the visitor has left before there was any.
func TestTheLogWarnsOnlyOfAChange(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	ok(t, db.Create(&ware{Name: "Rope"}).Error)
	var log bytes.Buffer
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer logs.UseDefault(nil)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for what, change := range map[string]func(db *gorm.DB) error{
		"Update": func(db *gorm.DB) error { return db.Model(&ware{}).Where("stock = ?", 0).Update("name", "Anchor").Error },
		"Delete": func(db *gorm.DB) error { return db.Where("stock = ?", 7).Delete(&ware{}).Error },
	} {
		if err := change(db.WithContext(gone)); !errors.Is(err, context.Canceled) || log.Len() > 0 {
			t.Errorf("%s for a visitor who has left: %v, and the log says %q", what, err, &log)
		}
		log.Reset()
	}

	broken := errors.New("the network has gone")
	ok(t, db.Callback().Row().Before("gorm:row").Register("test:broken", func(q *gorm.DB) { _ = q.AddError(broken) }))
	ok(t, db.Model(&ware{}).Where("stock = ?", 0).Update("name", "Anchor").Error)
	if !strings.Contains(log.String(), "do not hear of a change") || !strings.Contains(log.String(), broken.Error()) {
		t.Errorf("the log says %q of a change that nobody heard of", &log)
	}
}

// Many projects let SQLite have one connection. A signal that asks for something must not wait for the save that waits for it.
func TestASignalAsksTheDatabaseWithOneConnection(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	one, two := gallery{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}}, gallery{BasePage: page.BasePage{Title: "Two"}}
	ada := auth.User{Email: "ada@example.com", Password: "a long password", IsActive: true}
	text := func(s string) media.Document {
		return media.Document{Title: s, DownloadFilename: s + ".txt", Upload: strings.NewReader(s)}
	}
	menu, soup := text("menu"), text("soup")
	for _, row := range []any{&one, &two, &ada, &menu} {
		ok(t, db.Create(row).Error)
	}
	n := 0
	hooks.BeforeSave(func(ctx context.Context, _ any) error {
		n++
		return db.WithContext(ctx).Find(&[]note{}).Error
	})
	hooks.AfterSave(func(ctx context.Context, m any) error {
		return db.WithContext(ctx).Create(&note{Text: fmt.Sprintf("%T", m)}).Error
	})
	pool, err := db.DB()
	ok(t, err)
	pool.SetMaxOpenConns(1)
	defer pool.SetMaxOpenConns(0)
	for name, save := range map[string]func(db *gorm.DB) error{
		"a new page": func(db *gorm.DB) error { return db.Create(&gallery{BasePage: page.BasePage{Title: "Three"}}).Error },
		"a page":     func(db *gorm.DB) error { one.Title = "Uno"; return db.Save(&one).Error },
		"a title":    func(db *gorm.DB) error { return db.Model(&two).Update("title", "Due").Error },
		"a BasePage": func(db *gorm.DB) error {
			return db.Model(&page.BasePage{}).Where("id = ?", two.ID).Update("no_index", true).Error
		},
		"a revision": func(db *gorm.DB) error { return db.Scopes(page.Revision()).Save(&one).Error },
		"a new account": func(db *gorm.DB) error {
			return db.Create(&auth.User{Email: "bo@example.com", Password: "a long password"}).Error
		},
		"an account":     func(db *gorm.DB) error { ada.FirstName = "Ada"; return db.Save(&ada).Error },
		"a name":         func(db *gorm.DB) error { return db.Model(&ada).Update("last_name", "Marsh").Error },
		"a new document": func(db *gorm.DB) error { return db.Create(&soup).Error },
		"another file":   func(db *gorm.DB) error { menu.Upload = strings.NewReader("Rice"); return db.Save(&menu).Error },
		"a snippet":      func(db *gorm.DB) error { return db.Create(&ware{Name: "Rope"}).Error },
	} {
		ctx, stop := context.WithTimeout(t.Context(), 10*time.Second) // or it would wait for ever
		if n = 0; save(db.WithContext(ctx)) != nil || ctx.Err() != nil || n != 1 {
			t.Errorf("%s: %v, and %d signals came", name, save(db.WithContext(ctx)), n)
		}
		stop()
	}
}

// What GORM saves along with a page is stored together with it, or not at all.
func TestAPageAndItsRowsAreStoredTogether(t *testing.T) {
	db := relationsProject(t)
	ok(t, db.AutoMigrate(&endnote{}))
	hooks.BeforeSave(func(context.Context, *essay) error { return nil })
	t.Cleanup(hooks.Reset)
	e := essay{BasePage: page.BasePage{Title: "One"}, Notes: []endnote{{ID: 7, Text: "a"}}}
	ok(t, db.Create(&e).Error)
	ok(t, db.Callback().Create().Before("gorm:commit_or_rollback_transaction").Register("tests:late", func(db *gorm.DB) {
		if _, isPage := db.Statement.Dest.(*essay); isPage {
			_ = db.AddError(errors.New("too late"))
		}
	}))
	by := newClubber("late@example.com")
	if err := db.Create(&essay{BasePage: page.BasePage{Title: "Two"}, By: by, Notes: []endnote{{Text: "b"}}}).Error; err == nil {
		t.Error("the page was stored")
	}
	var pages, people, notes int64
	ok(t, db.Model(&essay{}).Where("title = ?", "Two").Count(&pages).Error)
	ok(t, db.Model(&clubber{}).Where("email = ?", "late@example.com").Count(&people).Error)
	ok(t, db.Model(&endnote{}).Where("text = ?", "b").Count(&notes).Error)
	if pages+people+notes != 0 {
		t.Errorf("left are %d pages, %d accounts and %d notes", pages, people, notes)
	}
}

// The visitor leaves while a signal is at work, such as one that sends a mail. What is stored is no error then.
func TestACreateWorksWhenTheVisitorLeavesDuringItsSignal(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	pool, err := db.DB()
	ok(t, err)
	defer pool.SetMaxOpenConns(0)
	for _, limit := range []int{0, 1} {
		pool.SetMaxOpenConns(limit)
		for name, row := range map[string]any{
			"a page":     &gallery{BasePage: page.BasePage{Title: fmt.Sprint("One ", limit), PublishedAt: new(time.Now())}},
			"an account": &auth.User{Email: fmt.Sprintf("ada%d@example.com", limit), Password: "a long password"},
			"a document": &media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")},
			"a snippet":  &ware{Name: "Rope"},
		} {
			ctx, leave := context.WithCancel(t.Context())
			hooks.Reset()
			hooks.AfterSave(func(context.Context, any) error { leave(); return nil })
			hooks.AfterPublish(func(context.Context, *gallery) error { leave(); return nil })
			if err := db.WithContext(ctx).Create(row).Error; err != nil || ctx.Err() == nil {
				t.Errorf("%s with a limit of %d: %v, and the visitor has left: %v", name, limit, err, ctx.Err() != nil)
			}
			leave()
		}
	}
}

// A signal that hangs ends with the time that somebody has given the save.
func TestASignalHasTheTimeOfItsSave(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	limited := 0
	hooks.AfterSave(func(ctx context.Context, _ any) error {
		if _, is := ctx.Deadline(); is {
			limited++
		}
		return nil
	})
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	ok(t, db.WithContext(ctx).Create(&ware{Name: "Rope"}).Error)
	ok(t, db.WithContext(ctx).Create(&gallery{BasePage: page.BasePage{Title: "One"}}).Error)
	if limited != 2 {
		t.Errorf("%d signals have a limit, want 2", limited)
	}
}

// A signal of a picture makes another one and deletes a third, with its own context.
func TestTheSearchHearsOfPicturesThatASignalChanges(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	picture := func(title string) *media.Image {
		var file bytes.Buffer
		ok(t, png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3))))
		return &media.Image{Title: title, Upload: &file}
	}
	first, gone := picture("Harbour"), picture("Lighthouse")
	ok(t, db.Create(first).Error)
	ok(t, db.Create(gone).Error)
	isDone := false
	hooks.AfterSave(func(ctx context.Context, _ *media.Image) error {
		if isDone {
			return nil
		}
		isDone = true
		return errors.Join(db.WithContext(ctx).Create(picture("Copycat")).Error, db.WithContext(ctx).Delete(gone).Error)
	})
	ok(t, db.Model(first).Update("alt_text", "The quay").Error)
	for word, want := range map[string]int{"copycat": 1, "lighthouse": 0, "quay": 1} {
		found, err := searchOf(withPlainDB{db}).Search(t.Context(), word, search.SearchOptions{})
		if ok(t, err); len(found) != want {
			t.Errorf("%s: the search finds %d, want %d", word, len(found), want)
		}
	}
}

type withPlainDB struct{ db *gorm.DB }

func (w withPlainDB) DB() *gorm.DB { return w.db }
