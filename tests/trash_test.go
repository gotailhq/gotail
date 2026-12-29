package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/logs"
	"gotail.org/internal/stored"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

func TestARestoredPageIsOnTheSiteAgain(t *testing.T) {
	defer hooks.Reset()
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	ctx := context.Background()
	news := project.publish(project.home, "news", &section{})
	project.publish(news, "ferry", &section{})
	shows := func(when string, want bool) {
		t.Helper()
		for _, path := range []string{"/news", "/news/ferry"} {
			if code, _ := project.visit(path); (code == http.StatusOK) != want {
				t.Errorf("%s %s answers %d", when, path, code)
			}
		}
		found, err := project.Search().Search(ctx, "ferry", search.SearchOptions{Live: true, Limit: 5})
		if err != nil || (len(found) == 1) != want {
			t.Errorf("%s the search finds %+v, %v", when, found, err)
		}
	}
	shows("at first", true)
	if err := project.Pages().DeletePage(ctx, news, true); err != nil {
		t.Fatal(err)
	}
	shows("after it was deleted", false)
	var e trash.Entry
	if err := project.DB().Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := project.Pages().RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	shows("after it was restored", true)
}

func TestNobodySeesAFileInTheTrash(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{})
	doc, err := project.Media().UploadDocument(t.Context(), media.Document{Title: "Menu", DownloadFilename: "menu.txt"}, strings.NewReader("Fish"))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := project.visit(doc.URL()); code != http.StatusOK || body != "Fish" {
		t.Fatalf("the file answers %d %q", code, body)
	}
	if err := project.Media().DeleteDocument(t.Context(), doc.ID); err != nil {
		t.Fatal(err)
	}
	var e trash.Entry
	if err := project.DB().Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if there, err := project.Media().Storage().Exists(t.Context(), e.File); !there || err != nil {
		t.Fatalf("the trash has no file %q, %v", e.File, err)
	}
	for _, path := range []string{doc.URL(), "/media/" + e.File, "/media/" + strings.ToUpper(e.File), "/media/" + strings.Replace(e.File, "/", "%5C", 1)} {
		if code, _ := project.visit(path); code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, code)
		}
	}
}

// farStorage lets the program wait until somebody unlocks it.
type farStorage struct {
	media.StorageBackend
	sync.Mutex
}

func (s *farStorage) Exists(ctx context.Context, path string) (bool, error) {
	s.Lock()
	defer s.Unlock()
	return s.StorageBackend.Exists(ctx, path)
}

// The program can end between two steps of deleting something. Then its files are still where visitors find them.
func TestNobodySeesWhatACrashHasLeftOfTheThingsInTheTrash(t *testing.T) {
	storage := &farStorage{StorageBackend: media.NewLocalBackend(t.TempDir())}
	project := newProject(t, gotail.Config{Storage: storage}, map[string]string{"section.html": ``}, &section{})
	library, ctx := project.Media(), t.Context()
	doc, err := library.UploadDocument(ctx, media.Document{Title: "Menu", DownloadFilename: "menu.txt"}, strings.NewReader("Fish"))
	if err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 40))); err != nil {
		t.Fatal(err)
	}
	img, err := library.UploadImage(ctx, media.Image{Title: "Quay"}, &picture)
	if err != nil {
		t.Fatal(err)
	}
	small, err := library.MakeRendition(ctx, img.ID, "width-20")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(library.DeleteDocument(ctx, doc.ID), library.Delete(ctx, img.ID)); err != nil {
		t.Fatal(err)
	}
	err = errors.Join(library.Storage().Save(ctx, doc.File, strings.NewReader("Fish")),
		library.Storage().Save(ctx, small.File, strings.NewReader("a picture")), project.DB().Create(small).Error)
	if err != nil {
		t.Fatal(err)
	}
	online := func(want bool) {
		t.Helper()
		for _, path := range []string{doc.URL(), library.FileURL(small.File)} {
			if code, _ := project.visit(path); (code == http.StatusOK) != want {
				t.Errorf("%s answers %d", path, code)
			}
		}
	}
	online(true)
	storage.Lock()
	unlock := time.AfterFunc(10*time.Second, storage.Unlock)
	if project.StartJobs(); !unlock.Stop() {
		t.Fatal("the program does not start before the storage has answered")
	}
	storage.Unlock()
	for _, file := range []string{doc.File, small.File} { // Windows deletes no file that a visitor has open, so nobody comes yet
		for there, end := true, time.Now().Add(10*time.Second); there && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			there, _ = storage.Exists(ctx, file)
		}
	}
	online(false)
}

// errorsOnly passes on the errors that are logged.
type errorsOnly chan string

func (errorsOnly) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelError }
func (e errorsOnly) WithAttrs([]slog.Attr) slog.Handler             { return e }
func (e errorsOnly) WithGroup(string) slog.Handler                  { return e }
func (e errorsOnly) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool { e <- r.Message + ": " + a.Value.String(); return true })
	return nil
}

// brokenStorage is one of a project, with a mistake in it.
type brokenStorage struct{ media.StorageBackend }

func (s brokenStorage) Delete(ctx context.Context, path string) error {
	if strings.Contains(path, "fine") {
		return s.StorageBackend.Delete(ctx, path)
	}
	panic("no bucket")
}

func TestAStorageThatPanicsDoesNotEndTheProgram(t *testing.T) {
	log := make(errorsOnly, 100)
	project := newProject(t, gotail.Config{Storage: brokenStorage{media.NewLocalBackend(t.TempDir())}, Logger: slog.New(log)}, map[string]string{"section.html": ``}, &section{})
	defer logs.UseDefault(nil)
	ctx := t.Context()
	doc, err := project.Media().UploadDocument(ctx, media.Document{Title: "Menu", DownloadFilename: "menu.txt"}, strings.NewReader("Fish"))
	if err != nil {
		t.Fatal(err)
	}
	if err := project.Media().DeleteDocument(ctx, doc.ID); err != nil {
		t.Errorf("the document is not in the trash bin because its file is still there: %v", err)
	}
	var old []trash.Entry
	for _, name := range []string{"old", "fine"} {
		old = append(old, trash.Entry{Kind: trash.Document, Title: name, File: "trash/" + name, DeletedAt: time.Now().UTC().AddDate(0, 0, -40),
			Data: []trash.Table{{Columns: []string{"file"}, Rows: [][]stored.Value{{{Text: new("documents/" + name)}}}}}})
	}
	ended := map[string]any{"token_hash": "ended", "user_id": 1, "expires_at": time.Now().UTC().Add(-time.Hour)}
	if err := errors.Join(project.DB().Create(&old).Error, project.DB().Table("gotail_sessions").Create(ended).Error); err != nil {
		t.Fatal(err)
	}
	project.StartJobs()
	missing := map[string]bool{"removing what was in the trash bin for too long: media: the storage has panicked: no bucket": true, "taking the files of deleted pictures and documents offline: media: the storage has panicked: no bucket": true}
	for end := time.After(10 * time.Second); len(missing) > 0; {
		select {
		case got := <-log: // what other tests have left running is in there, too
			maps.DeleteFunc(missing, func(want string, _ bool) bool { return strings.Contains(got, want) })
		case <-end:
			t.Fatalf("the log does not say %q", slices.Collect(maps.Keys(missing)))
		}
	}
	var left int64
	if err := project.DB().Table("gotail_sessions").Count(&left).Error; err != nil || left != 0 {
		t.Errorf("the rest of the work is not done: %d sessions are left, %v", left, err)
	}
	var stay []string
	if err := project.DB().Model(&trash.Entry{}).Order("title").Pluck("title", &stay).Error; err != nil || !slices.Equal(stay, []string{"Menu", "old"}) {
		t.Errorf("in the trash bin are still %q, %v", stay, err)
	}
}

type absentStorage struct {
	media.StorageBackend
	back chan struct{}
}

func (a absentStorage) Delete(context.Context, string) error {
	<-a.back
	return nil
}

// Run answers the first visitor after StartJobs.
func TestTheSiteDoesNotWaitForAStorageWhenItStarts(t *testing.T) {
	back := make(chan struct{})
	cfg := gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: absentStorage{media.NewLocalBackend(t.TempDir()), back}}
	app, err := gotail.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	defer close(back)
	row := trash.Table{Columns: []string{"file"}, Rows: [][]stored.Value{{{Text: new("documents/old")}}}}
	e := trash.Entry{Kind: trash.Document, Title: "old", File: "trash/old", Data: []trash.Table{row}, DeletedAt: time.Now().UTC().AddDate(0, 0, -31)}
	if err := app.DB().Create(&e).Error; err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	go func() {
		app.StartJobs()
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the start waits for the storage")
	}
}

func TestTheTrashIsEmptiedWhenTheTimeIsOver(t *testing.T) {
	for name, c := range map[string]struct {
		cfg  gotail.Config
		left []string
	}{
		"by default":              {gotail.Config{}, []string{"a day", "29 days"}},
		"after a week":            {gotail.Config{TrashRetentionDays: 7}, []string{"a day"}},
		"never":                   {gotail.Config{TrashRetentionDays: -1}, []string{"a day", "29 days", "31 days"}},
		"when it is switched off": {gotail.Config{DisableTrash: true}, []string{"a day", "29 days"}},
	} {
		t.Run(name, func(t *testing.T) {
			c.cfg.DB, c.cfg.SecretKey, c.cfg.MediaDir = testutil.NewMemoryDB(t), testutil.SecretKey, t.TempDir()
			app, err := gotail.New(c.cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			storage := app.Media().Storage()
			for title, days := range map[string]int{"a day": 1, "29 days": 29, "31 days": 31} {
				row := trash.Table{Columns: []string{"file"}, Rows: [][]stored.Value{{{Text: new("documents/" + title)}}}}
				e := trash.Entry{Kind: trash.Document, Title: title, File: "trash/" + title, Data: []trash.Table{row}, DeletedAt: time.Now().UTC().AddDate(0, 0, -days)}
				if err := errors.Join(app.DB().Create(&e).Error, storage.Save(t.Context(), e.File, strings.NewReader("x"))); err != nil {
					t.Fatal(err)
				}
			}
			app.StartJobs()
			slices.Sort(c.left)
			var left []string
			for end := time.Now().Add(10 * time.Second); left == nil || !slices.Equal(left, c.left) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if err := app.DB().Model(&trash.Entry{}).Order("title").Pluck("title", &left).Error; err != nil {
					t.Fatal(err)
				}
				slices.Sort(left)
			}
			if !slices.Equal(left, c.left) {
				t.Errorf("left are %q, want %q", left, c.left)
			}
			if there, _ := storage.Exists(t.Context(), "trash/31 days"); there != slices.Contains(c.left, "31 days") {
				t.Errorf("the file of 31 days ago is there: %v", there)
			}
		})
	}
}

func TestWithoutATrashThingsAreGoneRightAway(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	dir := t.TempDir()
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: dir, DisableTrash: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{app: app, cookie: signIn(t, app, "admin@test.dev", "pw-admin")}
	about := env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.E2EPage","title":"About","slug":"about"}`)["id"]
	doc, err := app.Media().UploadDocument(t.Context(), media.Document{Title: "Menu"}, strings.NewReader("Fish"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"pages/" + fmt.Sprint(about), "documents/" + fmt.Sprint(doc.ID)} {
		if w, _ := env.do(t, "DELETE", "/admin/api/"+path, ""); w.Code != http.StatusNoContent {
			t.Errorf("DELETE %s: %d %s", path, w.Code, w.Body)
		}
	}
	var trashed, revisions int64
	if err := errors.Join(app.DB().Table("gotail_trash").Count(&trashed).Error, app.DB().Table("gotail_revisions").Where("object_id = ?", about).Count(&revisions).Error); err != nil || trashed+revisions != 0 {
		t.Errorf("%d things in the trash and %d revisions, %v", trashed, revisions, err)
	}
	if there, _ := app.Media().Storage().Exists(t.Context(), doc.File); there {
		t.Error("the file is still there")
	}
	if w, out := env.do(t, "GET", "/admin/api/trash", ""); w.Code != http.StatusNotFound || out["error"] != "The trash bin is switched off." {
		t.Errorf("the trash answers %d %v", w.Code, out)
	}
	if out := env.must(t, "GET", "me", ""); out["trash_days"] != 0.0 {
		t.Errorf("the admin hears of %v days", out["trash_days"])
	}
	if out := env.must(t, "GET", "settings", ""); out["trash"] != false {
		t.Errorf("the settings offer the trash: %v", out)
	}
}

func trashEnv(t *testing.T, cfg gotail.Config, types ...page.PageInterface) (*project, *testEnv) {
	t.Helper()
	p := newProject(t, cfg, map[string]string{"section.html": `{{.Title}}`}, types...)
	if _, err := p.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	return p, &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}
}

// keepForeignKeys does for SQLite what PostgreSQL always does.
func keepForeignKeys(t *testing.T, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if db.Dialector.Name() == "sqlite" {
		pool.SetMaxOpenConns(1) // it is a matter of the connection
		if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
			t.Fatal(err)
		}
	}
}

type book struct {
	ID       uint
	Title    string
	WriterID uint
	Reviews  []bookReview `gorm:"constraint:OnDelete:CASCADE"`
}

type bookReview struct {
	ID       uint
	BookID   uint
	WriterID uint
	Writer   *writer `gorm:"constraint:OnDelete:CASCADE"`
}

type award struct {
	ID   uint
	Name string
}

type writer struct {
	ID     uint
	Name   string  `json:"name"`
	Books  []book  `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Awards []award `gorm:"many2many:writer_awards;constraint:OnDelete:CASCADE" json:"-"`
}

func (writer) TableName() string   { return "writers" }
func (writer) DisplayName() string { return "Writers" }

type comment struct {
	ID     uint
	PageID uint
	Page   *page.BasePage `gorm:"constraint:OnDelete:CASCADE"`
}

func TestRowsThatGoWithAThingComeBackWithIt(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&writer{})
	p, env := trashEnv(t, gotail.Config{}, &section{})
	db := p.DB()
	keepForeignKeys(t, db)
	if err := db.AutoMigrate(&award{}, &writer{}, &book{}, &bookReview{}, &comment{}); err != nil {
		t.Fatal(err)
	}
	ada := writer{Name: "Ada", Books: []book{{Title: "One"}, {Title: "Two"}}, Awards: []award{{Name: "Best"}, {Name: "Second"}}}
	if err := db.Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	news := p.publish(p.home, "news", &section{})
	if err := errors.Join(db.Create(&bookReview{BookID: ada.Books[0].ID, WriterID: ada.ID}).Error, db.Create(&comment{PageID: news.ID}).Error); err != nil {
		t.Fatal(err)
	}
	counted := func() string {
		t.Helper()
		var n [4]int64
		for i, table := range []string{"books", "book_reviews", "writer_awards", "comments"} {
			if err := db.Table(table).Count(&n[i]).Error; err != nil {
				t.Fatal(err)
			}
		}
		return fmt.Sprintf("%d books, %d reviews, %d awards, %d comments", n[0], n[1], n[2], n[3])
	}
	var entries []any
	for _, path := range []string{fmt.Sprintf("snippets/writers/%d", ada.ID), fmt.Sprintf("pages/%d", news.ID)} {
		entries = append(entries, env.must(t, "DELETE", path, "")["trashed"])
	}
	if got := counted(); got != "0 books, 0 reviews, 0 awards, 0 comments" {
		t.Fatalf("after the deletion there are %s", got)
	}
	if err := db.Delete(&award{}, ada.Awards[0].ID).Error; err != nil { // so its row has nothing to refer to
		t.Fatal(err)
	}
	var log strings.Builder
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer logs.UseDefault(nil)
	for _, e := range entries {
		env.must(t, "POST", fmt.Sprintf("trash/%v/restore", e), "{}")
	}
	if got := counted(); got != "2 books, 1 reviews, 1 awards, 1 comments" {
		t.Errorf("back are %s", got)
	}
	if got := log.String(); strings.Count(got, "could not come back") != 1 || !strings.Contains(got, "of=Ada table=writer_awards rows=1 error=") {
		t.Errorf("the log says\n%s\nwant which rows did not come back", got)
	}
}

type maker struct {
	ID   uint
	Name string `json:"name"`
}

func (maker) TableName() string   { return "makers" }
func (maker) DisplayName() string { return "Makers" }

// The tables are those of a program that had them before it had GoTail.
func TestWhatHasReferredToADeletedThingRefersToItAgain(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&maker{})
	p, env := trashEnv(t, gotail.Config{}, &section{})
	db := p.DB()
	keepForeignKeys(t, db)
	news := p.publish(p.home, "news", &section{})
	below := p.publish(news.GetBasePage(), "below", &section{})
	run := func(queries ...string) {
		t.Helper()
		for _, sql := range queries {
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	run("CREATE TABLE goods (id integer PRIMARY KEY, name text NOT NULL, maker_id integer REFERENCES makers (id) ON DELETE SET NULL, seller_id integer DEFAULT 2 REFERENCES makers (id) ON DELETE SET DEFAULT)",
		"CREATE TABLE stands (street text, number integer, page_id bigint REFERENCES gotail_pages (id) ON DELETE SET NULL, PRIMARY KEY (street, number))",
		"INSERT INTO makers (id, name) VALUES (1, 'Ada'), (2, 'Nobody'), (3, 'Yann')",
		"INSERT INTO goods VALUES (1, 'Rope', 1, 1), (2, 'Hook', 1, 1), (3, 'Sail', 3, 3), (4, 'Oar', 1, 1), (5, 'Net', 1, 1)",
		fmt.Sprintf("INSERT INTO stands VALUES ('Quay', 1, %d), ('Quay', 2, %d), ('Pier', 1, %d)", news.ID, below.ID, below.ID))
	stored := func() string {
		t.Helper()
		var goods, stands []string
		if err := errors.Join(
			db.Raw("SELECT name || ' ' || coalesce(maker_id, 0) || ' ' || coalesce(seller_id, 0) FROM goods ORDER BY id").Scan(&goods).Error,
			db.Raw("SELECT street || ' ' || number || ' ' || coalesce(page_id, 0) FROM stands ORDER BY street, number").Scan(&stands).Error,
		); err != nil {
			t.Fatal(err)
		}
		return strings.Join(append(goods, stands...), ", ")
	}
	var entries []any
	for _, path := range []string{"snippets/makers/1", fmt.Sprintf("pages/%d?cascade=true", news.ID)} {
		entries = append(entries, env.must(t, "DELETE", path, "")["trashed"])
	}
	if got := stored(); got != "Rope 0 2, Hook 0 2, Sail 3 3, Oar 0 2, Net 0 2, Pier 1 0, Quay 1 0, Quay 2 0" {
		t.Fatalf("after the deletion there are %s", got)
	}
	run("UPDATE goods SET maker_id = 3, seller_id = 3 WHERE id = 2", "DELETE FROM goods WHERE id = 4") // by somebody else, meanwhile
	for _, e := range entries {
		env.must(t, "POST", fmt.Sprintf("trash/%v/restore", e), "{}")
	}
	if got, want := stored(), fmt.Sprintf("Rope 1 1, Hook 3 3, Sail 3 3, Net 1 1, Pier 1 %d, Quay 1 %d, Quay 2 %d", below.ID, news.ID, below.ID); got != want {
		t.Errorf("after the restore there are %s, want %s", got, want)
	}
}

func TestAPageThatAnotherTableNeedsStays(t *testing.T) {
	p, env := trashEnv(t, gotail.Config{}, &section{})
	keepForeignKeys(t, p.DB())
	news := p.publish(p.home, "news", &section{Intro: "Fish"})
	for _, sql := range []string{"CREATE TABLE bookings (page_id bigint REFERENCES gotail_pages (id))", fmt.Sprintf("INSERT INTO bookings VALUES (%d)", news.ID)} {
		if err := p.DB().Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	w, out := env.do(t, "DELETE", fmt.Sprintf("/admin/api/pages/%d", news.ID), "")
	if w.Code != http.StatusConflict || out["error"] != "Something else still uses this, so it cannot be deleted." {
		t.Errorf("deleting answers %d %v", w.Code, out)
	}
	if code, _ := p.visit("/news"); code != http.StatusOK {
		t.Errorf("the page answers %d", code)
	}
}

type ropeInMetres struct {
	ID   uint
	Name string `json:"name"`
	Size int    `json:"size"`
}

func (ropeInMetres) TableName() string   { return "ropes" }
func (ropeInMetres) DisplayName() string { return "Ropes" }

type ropeInWords struct {
	ID   uint
	Name string `json:"name"`
	Size string `json:"size"`
}

func (ropeInWords) TableName() string   { return "ropes" }
func (ropeInWords) DisplayName() string { return "Ropes" }

type creditedPhoto struct {
	media.Image `gorm:"embedded"`
	Credit      string `json:"credit"`
}

func (creditedPhoto) TableName() string { return "photos" }

func TestAThingComesBackIntoATableThatHasChanged(t *testing.T) {
	defer snippet.ResetSnippets()
	db := testutil.NewTestDB(t)
	t.Chdir(t.TempDir())
	start := func(images media.ImageModel, rope snippet.SnippetInterface) (*project, *testEnv) {
		fresh, err := gorm.Open(db.Dialector, &gorm.Config{Logger: db.Logger}) // a connection remembers the types of the columns
		if err != nil {
			t.Fatal(err)
		}
		if pool, err := fresh.DB(); err == nil {
			t.Cleanup(func() { _ = pool.Close() })
		}
		snippet.ResetSnippets()
		snippet.RegisterSnippet(rope)
		p := startProject(t, gotail.Config{DB: fresh, SecretKey: testutil.SecretKey, ImageModel: images}, map[string]string{"section.html": ``}, &section{})
		return p, &testEnv{app: p.App}
	}
	p, env := start(nil, &ropeInMetres{})
	if _, err := p.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	env.cookie = signIn(t, p.App, "admin@test.dev", "pw-admin")
	if err := db.Create(&ropeInMetres{Name: "Hawser", Size: 8}).Error; err != nil {
		t.Fatal(err)
	}
	img, err := p.Media().UploadImage(t.Context(), media.Image{Title: "Crane"}, onePixel(t))
	if err != nil {
		t.Fatal(err)
	}
	photo := env.must(t, "DELETE", fmt.Sprintf("media/%d", img.ID), "")["trashed"]
	rope := env.must(t, "DELETE", "snippets/ropes/1", "")["trashed"]
	_ = p.Close()

	if db.Dialector.Name() == "postgres" {
		if err := db.Exec("ALTER TABLE ropes ALTER COLUMN size TYPE text").Error; err != nil {
			t.Fatal(err)
		}
	}
	cookie := env.cookie
	p, env = start(&creditedPhoto{}, &ropeInWords{})
	env.cookie = cookie
	for _, e := range []any{photo, rope} {
		env.must(t, "POST", fmt.Sprintf("trash/%v/restore", e), "{}")
	}
	if _, err := p.Media().GetImage(t.Context(), img.ID); err != nil {
		t.Errorf("the image: %v", err)
	}
	var back ropeInWords
	if err := p.DB().Take(&back, 1).Error; err != nil || back.Size != "8" {
		t.Errorf("the rope is %+v, %v", back, err)
	}
}

func onePixel(t *testing.T) io.Reader {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return &b
}

type gauge struct {
	ID    uint
	Name  string  `json:"name"`
	Level float64 `json:"level"`
}

func (gauge) TableName() string   { return "gauges" }
func (gauge) DisplayName() string { return "Gauges" }

func TestANumberThatIsNoneCanBeDeleted(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&gauge{})
	p, env := trashEnv(t, gotail.Config{}, &section{})
	if err := p.DB().Create(&gauge{Name: "Tide", Level: math.Inf(1)}).Error; err != nil {
		t.Fatal(err)
	}
	out := env.must(t, "DELETE", "snippets/gauges/1", "")
	env.must(t, "POST", fmt.Sprintf("trash/%v/restore", out["trashed"]), "{}")
	var back gauge
	if err := p.DB().Take(&back, 1).Error; err != nil || !math.IsInf(back.Level, 1) {
		t.Errorf("back is %+v, %v", back, err)
	}
}
