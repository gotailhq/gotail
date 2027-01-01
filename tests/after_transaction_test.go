package tests

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"weak"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
)

// Until a transaction is over nobody knows whether it stays, and on SQLite nobody else can write.
func TestSignalsWaitForTheEndOfATransaction(t *testing.T) {
	for name, prepare := range map[string]bool{"as usual": false, "with prepared statements": true} {
		t.Run(name, func(t *testing.T) { signalsInTransactions(t, prepare) })
	}
}

func signalsInTransactions(t *testing.T, prepare bool) {
	t.Chdir(t.TempDir())
	cfg := gotail.Config{DB: testutil.NewTestDB(t).Session(&gorm.Session{PrepareStmt: prepare}), SecretKey: testutil.SecretKey}
	p := startProject(t, cfg, map[string]string{"gallery.html": `{{.Title}}`}, &gallery{})
	defer hooks.Reset()
	db := p.DB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AutoMigrate(&note{}))
	// A signal saves with the plain handle, and finds what it hears of.
	say := func(what, title string, of any, id uint) error {
		var n int64
		if err := db.Model(of).Where("id = ?", id).Count(&n).Error; err != nil || n == 0 {
			what += " too early"
		}
		return db.Create(&note{Text: strings.TrimSpace(what + " " + title)}).Error
	}
	hooks.AfterSave(func(_ context.Context, g *gallery) error { return say("saved", g.Title, &page.BasePage{}, g.ID) })
	hooks.AfterPublish(func(_ context.Context, g *gallery) error { return say("published", g.Title, &page.BasePage{}, g.ID) })
	hooks.AfterUpdate(func(_ context.Context, g *gallery) error { return say("updated", g.Title, &page.BasePage{}, g.ID) })
	hooks.AfterMove(func(_ context.Context, p *page.BasePage, from, to string) error {
		return say("moved", from+" "+to, &page.BasePage{}, p.ID)
	})
	hooks.AfterSave(func(_ context.Context, u *auth.User) error { return say("saved", u.FirstName, &auth.User{}, u.ID) })
	hooks.AfterSave(func(_ context.Context, d *media.Document) error {
		return say("saved", d.Title, &media.Document{}, d.ID)
	})
	hooks.AfterSubmit(func(_ context.Context, g *gallery, r hooks.Review) error {
		return say("submitted", g.Title+" "+r.Note, &page.BasePage{}, g.ID)
	})
	heard := func(when string, want ...string) {
		t.Helper()
		var got []string
		must(db.Model(&note{}).Order("id").Pluck("text", &got).Error)
		must(db.Exec("DELETE FROM notes").Error)
		if !slices.Equal(got, want) {
			t.Errorf("%s: the signals said %q, want %q", when, got, want)
		}
	}
	online := func(title string) *gallery {
		return &gallery{BasePage: page.BasePage{Title: title, PublishedAt: new(time.Now())}}
	}
	files := func() (names []string) {
		_ = filepath.WalkDir("media", func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				names = append(names, d.Name())
			}
			return nil
		})
		return names
	}

	one := online("One")
	start := time.Now()
	must(db.Transaction(func(tx *gorm.DB) error {
		var g gallery // the same struct for several pages
		for _, title := range []string{"Draft", "Second"} {
			g = gallery{BasePage: page.BasePage{Title: title}}
			if err := tx.Create(&g).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(one).Error; err != nil {
			return err
		}
		one.Title = "Changed in hand"
		ada := auth.User{Email: "ada@example.com", Password: "a long password", FirstName: "Ada"}
		menu := media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}
		err := errors.Join(tx.Create(&ada).Error, tx.Create(&menu).Error, tx.Create(&page.Review{PageID: g.ID, SubmittedBy: ada.ID, Note: "please"}).Error)
		ada.FirstName, menu.Title = "Eve", "Soup"
		return err
	}))
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("something has waited: %s", took)
	}
	heard("stored", "saved Draft", "saved Second", "published One", "saved Ada", "saved Menu", "submitted Second please")
	if _, body := p.visit("/one"); body != "One" {
		t.Errorf("visitors see %q", body)
	}
	if found, err := searchOf(p).Search(t.Context(), "One", search.SearchOptions{}); err != nil || len(found) != 1 {
		t.Errorf("the search finds %+v, %v", found, err)
	}

	// What fails has never happened.
	before := files()
	fails := errors.New("changed my mind")
	err := db.Transaction(func(tx *gorm.DB) error {
		soup := media.Document{Title: "Soup", DownloadFilename: "soup.txt", Upload: strings.NewReader("Soup")}
		return errors.Join(tx.Create(online("Never")).Error, tx.Create(&soup).Error, tx.Model(one).Update("title", "Nobody").Error, tx.Delete(one).Error, fails)
	})
	if err == nil || err.Error() != fails.Error() {
		t.Errorf("the transaction says %v", err)
	}
	heard("rolled back")
	if now := files(); !slices.Equal(now, before) {
		t.Errorf("the files are %q, and before they were %q", now, before)
	}
	if _, body := p.visit("/one"); body != "One" {
		t.Errorf("visitors see %q", body)
	}

	// A part of it fails, and the rest stays.
	must(db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(online("Outer")).Error; err != nil {
			return err
		}
		if err := tx.Transaction(func(tx *gorm.DB) error { return errors.Join(tx.Create(online("Inner")).Error, fails) }); err == nil {
			t.Error("the inner one has not failed")
		}
		if err := tx.Transaction(func(tx *gorm.DB) error { return tx.Create(online("Good")).Error }); err != nil {
			return err
		}
		return tx.Create(online("Last")).Error
	}))
	heard("with a part that fails", "published Outer", "published Good", "published Last")

	// By hand, with the usual defer.
	func() {
		tx := db.Begin()
		defer tx.Rollback()
		must(tx.Error)
		must(tx.First(one, one.ID).Error)
		one.Slug = "uno"
		must(tx.Save(one).Error)
		must(tx.Create(&rbac.Role{Name: "press", Permissions: []rbac.Perm{rbac.PermPageView}}).Error)
		must(tx.Commit().Error)
		heard("after Commit", "moved /one /uno", "updated One")
	}()
	heard("after the deferred Rollback")
	if !rbac.PermPageView.Allows(&auth.User{Role: "press"}) {
		t.Error("the new group does not count after the transaction")
	}

	// A signal may begin a transaction as well, whose signals come after it.
	hooks.AfterSave(func(_ context.Context, g *gallery) error {
		if g.Title != "First" {
			return nil
		}
		return db.Transaction(func(tx *gorm.DB) error {
			return tx.Create(&gallery{BasePage: page.BasePage{Title: "From a signal"}}).Error
		})
	})
	must(db.Transaction(func(tx *gorm.DB) error { return tx.Create(&gallery{BasePage: page.BasePage{Title: "First"}}).Error }))
	heard("from a signal", "saved First", "saved From a signal")
}

// A signal may save the very thing that it was called for. It is called once, and everybody else hears of what it has done.
func TestASignalSavesWhatItWasCalledFor(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"gallery.html": `{{.Title}}`}, &gallery{})
	defer hooks.Reset()
	db := p.DB()
	calls := map[string]int{}
	again := func(what string, own any, column, value string) error {
		if calls[what]++; calls[what] > 20 {
			return errors.New("this never ends")
		}
		return db.Model(own).Update(column, value).Error
	}
	hooks.AfterSave(func(_ context.Context, g *gallery) error { return again("draft", g, "title", g.Title+" saved") })
	hooks.AfterPublish(func(_ context.Context, b *page.BasePage) error { return again("online", b, "title", b.Title+" online") })
	hooks.AfterUpdate(func(_ context.Context, g *gallery) error { return again("changed", g, "og_title", "For others") })
	hooks.AfterSave(func(_ context.Context, u *auth.User) error {
		return again("account", u, "first_name", u.FirstName+" saved")
	})
	hooks.AfterSave(func(_ context.Context, d *media.Document) error {
		if calls["document"]++; calls["document"] > 20 {
			return errors.New("this never ends")
		}
		d.Upload = strings.NewReader("Soup")
		return db.Save(d).Error
	})

	draft, live := gallery{BasePage: page.BasePage{Title: "Quay"}}, gallery{BasePage: page.BasePage{Title: "Pier", PublishedAt: new(time.Now())}}
	ada := auth.User{Email: "ada@example.com", Password: "a long password", FirstName: "Ada"}
	menu := media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}
	if err := errors.Join(db.Create(&draft).Error, db.Create(&live).Error, db.Create(&ada).Error, db.Create(&menu).Error); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.First(&draft, draft.ID).Error, db.First(&live, live.ID).Error, db.First(&ada, ada.ID).Error, db.First(&menu, menu.ID).Error); err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"draft": 1, "online": 1, "changed": 1, "account": 1, "document": 1}; !maps.Equal(calls, want) {
		t.Errorf("the calls are %v, want %v", calls, want)
	}
	if draft.Title != "Quay saved" || live.Title != "Pier online" || live.OGTitle != "For others" || ada.FirstName != "Ada saved" {
		t.Errorf("stored are %q, %q for others %q, and %q", draft.Title, live.Title, live.OGTitle, ada.FirstName)
	}
	if file, err := menu.Open(); err != nil {
		t.Error(err)
	} else if content, _ := io.ReadAll(file); string(content) != "Soup" || file.Close() != nil {
		t.Errorf("the document has %q", content)
	}
	if _, body := p.visit("/pier"); body != "Pier online" {
		t.Errorf("visitors see %q", body)
	}
	if found, err := searchOf(p).Search(t.Context(), "online", search.SearchOptions{}); err != nil || len(found) != 1 {
		t.Errorf("the search finds %+v, %v", found, err)
	}
}

// volume is a page that leads to other rows and structs, and some of them lead back to it.
type volume struct {
	page.BasePage `gorm:"embedded"`
	Tags          []string    `json:"tags" gorm:"serializer:json"`
	Notes         []*marginal `json:"-" gorm:"foreignKey:VolumeID;-:migration"`
	Shelf         *shelf      `json:"-" gorm:"-"`
}

type marginal struct {
	ID, VolumeID uint
	Text         string
}

type shelf struct{ Volumes []*volume }

func (volume) ContentType() string          { return "tests.Volume" }
func (volume) TemplatePath() string         { return "templates/volume.html" }
func (volume) AllowedParentTypes() []string { return nil }
func (volume) AllowedChildTypes() []string  { return nil }

// AfterCreate is a method for GORM.
func (v *volume) AfterCreate(tx *gorm.DB) error {
	if len(v.Notes) == 0 {
		return nil
	}
	return tx.Create(&media.Document{Title: "Cover of " + v.Title, DownloadFilename: "cover.txt", Upload: strings.NewReader("Cover")}).Error
}

func volumes(t *testing.T) *gorm.DB {
	p := newProject(t, gotail.Config{}, map[string]string{"volume.html": `{{.Title}}`}, &volume{})
	t.Cleanup(hooks.Reset)
	if err := p.DB().AutoMigrate(&marginal{}); err != nil {
		t.Fatal(err)
	}
	return p.DB()
}

// The signals come later and need what was stored, and until then the project goes on with its structs.
func TestAStructInATransactionStaysYours(t *testing.T) {
	db := volumes(t)
	var heard []string
	hooks.AfterSave(func(_ context.Context, v *volume) error {
		heard = append(heard, v.Title+" "+strings.Join(v.Tags, ","))
		return nil
	})
	hooks.AfterSave(func(_ context.Context, d *media.Document) error { heard = append(heard, d.Title); return nil })

	in, first := &shelf{}, &marginal{Text: "First"}
	sea := &volume{BasePage: page.BasePage{Title: "Sea"}, Tags: []string{"boats"}, Notes: []*marginal{first}, Shelf: in}
	in.Volumes = []*volume{sea}
	var menu media.Document
	var file weak.Pointer[strings.Reader]
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(sea).Error; err != nil {
			return err
		}
		sea.Title, sea.Tags[0] = "Used again", "nets"
		for _, title := range []string{"Never", "Menu"} { // the second try has its own ID and file
			upload := strings.NewReader(strings.Repeat(title, 1000))
			file = weak.Make(upload)
			menu = media.Document{Title: title, DownloadFilename: "menu.txt", Upload: upload}
			err := tx.Transaction(func(tx *gorm.DB) error {
				if err := tx.Create(&menu).Error; err != nil || title == "Menu" {
					return err
				}
				return errors.New("not like this")
			})
			if (err != nil) != (title == "Never") {
				return err
			}
		}
		runtime.GC()
		if file.Value() != nil {
			t.Error("the file stays in memory until the transaction is over")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Sea boats", "Cover of Sea", "Menu"}; !slices.Equal(heard, want) {
		t.Errorf("the signals said %q, want %q", heard, want)
	}
	if sea.ID == 0 || sea.Shelf != in || sea.Notes[0] != first || first.ID == 0 || first.VolumeID != sea.ID {
		t.Errorf("the page in hand is %+v, and its note %+v", sea, first)
	}
	var stored media.Document
	if err := db.Where("title = ?", "Menu").First(&stored).Error; err != nil || menu.ID != stored.ID || menu.File != stored.File {
		t.Errorf("the document in hand is %+v, and the stored one %+v, %v", menu, stored, err)
	}
}

// For a library that knows nothing of GORM.
func TestTheTransactionOfDatabaseSQL(t *testing.T) {
	db := volumes(t)
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, err := tx.Statement.ConnPool.(interface{ SQLTx() *sql.Tx }).SQLTx().Exec("INSERT INTO marginals (text) VALUES ('By hand')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var found marginal
	if err := db.First(&found).Error; err != nil || found.Text != "By hand" {
		t.Errorf("%+v, %v", found, err)
	}
}

func TestSavepointsByHand(t *testing.T) {
	db := volumes(t)
	var heard []string
	hooks.AfterSave(func(_ context.Context, v *volume) error { heard = append(heard, v.Title); return nil })
	for name, back := range map[string]func(tx *gorm.DB, save func(title string) error) error{
		"GORM": func(tx *gorm.DB, save func(string) error) error {
			return errors.Join(tx.SavePoint("here").Error, save("Never"), tx.RollbackTo("here").Error)
		},
		"SQL": func(tx *gorm.DB, save func(string) error) error {
			return errors.Join(tx.Exec("savepoint Here;").Error, save("Never"), tx.Exec("ROLLBACK TO SAVEPOINT here;").Error)
		},
		"released": func(tx *gorm.DB, save func(string) error) error {
			return errors.Join(tx.SavePoint("here").Error, save("Never"), tx.SavePoint("here").Error, save("Nor this"),
				tx.Exec("RELEASE SAVEPOINT here").Error, tx.RollbackTo("here").Error)
		},
	} {
		heard = nil
		if err := db.Transaction(func(tx *gorm.DB) error {
			save := func(title string) error {
				return tx.Create(&volume{BasePage: page.BasePage{Title: title + " " + name}}).Error
			}
			return errors.Join(save("Before"), back(tx, save), save("After"))
		}); err != nil {
			t.Fatal(name, err)
		}
		if want := []string{"Before " + name, "After " + name}; !slices.Equal(heard, want) {
			t.Errorf("%s: the signals said %q, want %q", name, heard, want)
		}
	}
}

// The time that a statement has may be over when the transaction is stored.
func TestTheTimeOfAStatementInATransaction(t *testing.T) {
	db := volumes(t)
	say := func(ctx context.Context, text string) error {
		return db.WithContext(ctx).Create(&marginal{Text: text}).Error
	}
	hooks.AfterPublish(func(ctx context.Context, v *volume) error { return say(ctx, v.Title) })
	hooks.AfterSave(func(ctx context.Context, u *auth.User) error { return say(ctx, u.FirstName) })
	hooks.AfterSave(func(ctx context.Context, d *media.Document) error { return say(ctx, d.Title) })
	if err := db.Transaction(func(tx *gorm.DB) error {
		ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
		defer stop()
		tx = tx.WithContext(ctx)
		err := errors.Join(tx.Create(&volume{BasePage: page.BasePage{Title: "Sea", PublishedAt: new(time.Now())}}).Error,
			tx.Create(&auth.User{Email: "ada@example.com", Password: "a long password", FirstName: "Ada"}).Error,
			tx.Create(&media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}).Error)
		<-ctx.Done() // the rest of it takes longer
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var said []string
	if err := db.Model(&marginal{}).Order("id").Pluck("text", &said).Error; err != nil || !slices.Equal(said, []string{"Sea", "Ada", "Menu"}) {
		t.Errorf("the signals have stored %q, %v", said, err)
	}
}

// Several transactions share the only connection, and what comes after each of them needs it as well.
func TestTransactionsWithOneConnection(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := gotail.Config{DB: testutil.NewTestDB(t).Session(&gorm.Session{PrepareStmt: true}), SecretKey: testutil.SecretKey}
	db := startProject(t, cfg, map[string]string{"gallery.html": `{{.Title}}`}, &gallery{}).DB()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	done := make(chan error)
	for _, title := range []string{"Quay", "Pier", "Buoy"} {
		go func() {
			done <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				return errors.Join(tx.Create(&media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}).Error,
					tx.Create(&gallery{BasePage: page.BasePage{Title: title, PublishedAt: new(time.Now())}}).Error)
			})
		}()
	}
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// The draft that has gone online is the published one in the history, also when the next one has begun before the transaction was over.
func TestTheHistoryAfterATransaction(t *testing.T) {
	db := volumes(t)
	v := volume{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}}
	err := db.Create(&v).Error
	v.Title = "Two"
	err = errors.Join(err, db.Scopes(page.Revision()).Save(&v).Error, db.Transaction(func(tx *gorm.DB) error {
		var draft volume
		err := errors.Join(tx.Scopes(page.Revision()).First(&draft, v.ID).Error, tx.Save(&draft).Error)
		draft.Title = "Three"
		return errors.Join(err, tx.Scopes(page.Revision()).Save(&draft).Error)
	}))
	var history []string
	err = errors.Join(err, db.Model(&versioning.Revision{}).Where("object_id = ?", v.ID).Order("id").Pluck("status", &history).Error)
	if want := []string{"published", "published + draft"}; err != nil || !slices.Equal(history, want) {
		t.Errorf("the history is %q, want %q, %v", history, want, err)
	}
}
