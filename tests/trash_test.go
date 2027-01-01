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
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/logs"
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
	if err := pagesOf(project).DeletePage(ctx, news, true); err != nil {
		t.Fatal(err)
	}
	shows("after it was deleted", false)
	var e trash.Entry
	if err := project.DB().Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := pagesOf(project).RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	shows("after it was restored", true)
}

func TestNobodySeesAFileInTheTrash(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{})
	doc := testutil.Stored(t, project.DB(), media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")})
	if code, body := project.visit(doc.URL()); code != http.StatusOK || body != "Fish" {
		t.Fatalf("the file answers %d %q", code, body)
	}
	if err := mediaOf(project).DeleteDocument(t.Context(), doc.ID); err != nil {
		t.Fatal(err)
	}
	var f media.FormerFile
	if err := project.DB().Take(&f).Error; err != nil {
		t.Fatal(err)
	}
	if there, err := mediaOf(project).Storage().Exists(t.Context(), f.Kept); !there || err != nil {
		t.Fatalf("the trash has no file %q, %v", f.Kept, err)
	}
	for _, path := range []string{doc.URL(), "/media/" + f.Kept, "/media/" + strings.ToUpper(f.Kept), "/media/" + strings.Replace(f.Kept, "/", "%5C", 1)} {
		if code, _ := project.visit(path); code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, code)
		}
	}
}

// GoTail keeps a page for a minute, and the file of a picture that is deleted is gone right away.
func TestAPageShowsWhatCodeDoesWithItsPictures(t *testing.T) {
	project := newProject(t, gotail.Config{ImageModel: &photo{}}, map[string]string{"gallery.html": `{{.Cover.HTML}}{{.Program.HTML}}`}, &gallery{})
	defer hooks.Reset()
	crane := testutil.Stored(t, project.DB(), media.Image{Title: "Crane", Upload: onePixel(t)})
	plan := testutil.Stored(t, project.DB(), media.Document{Title: "Plan", Upload: strings.NewReader("Plan")})
	project.publish(project.home, "harbour", &gallery{Cover: media.ImageRef(crane.ID), Program: media.DocumentRef(plan.ID)})
	for _, row := range []any{&photo{Image: *crane}, plan} {
		address := crane.URL()
		if row == any(plan) {
			address = plan.URL()
		}
		if _, body := project.visit("/harbour"); !strings.Contains(body, address) {
			t.Fatalf("at first the page has no %s: %s", address, body)
		}
		if err := project.DB().Delete(row).Error; err != nil {
			t.Fatal(err)
		}
		if _, body := project.visit("/harbour"); strings.Contains(body, address) {
			t.Errorf("the page still has %s", address)
		}
		if err := project.DB().Unscoped().Model(row).Update("deleted_at", nil).Error; err != nil {
			t.Fatal(err)
		}
		if _, body := project.visit("/harbour"); !strings.Contains(body, address) {
			t.Errorf("%s is back, and the page has only %s", address, body)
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
	library, ctx := mediaOf(project), t.Context()
	doc := testutil.Stored(t, project.DB(), media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")})
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 40))); err != nil {
		t.Fatal(err)
	}
	img := testutil.Stored(t, project.DB(), media.Image{Title: "Quay", Upload: &picture})
	small, err := library.MakeRendition(ctx, img.ID, "width-20")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(library.DeleteDocument(ctx, doc.ID), library.Delete(ctx, img.ID)); err != nil {
		t.Fatal(err)
	}
	err = errors.Join(library.Storage().Save(ctx, doc.File, strings.NewReader("Fish")),
		library.Storage().Save(ctx, small.File, strings.NewReader("a picture")))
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

func (brokenStorage) Delete(context.Context, string) error { panic("no bucket") }

func TestAStorageThatPanicsDoesNotEndTheProgram(t *testing.T) {
	log := make(errorsOnly, 100)
	project := newProject(t, gotail.Config{Storage: brokenStorage{media.NewLocalBackend(t.TempDir())}, Logger: slog.New(log)}, map[string]string{"section.html": ``}, &section{})
	defer logs.UseDefault(nil)
	ctx := t.Context()
	doc := testutil.Stored(t, project.DB(), media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")})
	if err := mediaOf(project).DeleteDocument(ctx, doc.ID); err != nil {
		t.Errorf("the document is not in the trash bin because its file is still there: %v", err)
	}
	ended := map[string]any{"token_hash": "ended", "user_id": 1, "expires_at": time.Now().UTC().Add(-time.Hour)}
	if err := errors.Join(project.DB().Model(&trash.Entry{}).Where("title = 'Menu'").Update("deleted_at", time.Now().UTC().AddDate(0, 0, -40)).Error,
		project.DB().Table("gotail_sessions").Create(ended).Error); err != nil {
		t.Fatal(err)
	}
	project.StartJobs()
	missing := map[string]bool{"tidying up the files of pictures and documents: document 1: media: the storage has panicked: no bucket": true}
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
	was := media.FormerFile{File: "documents/old", Kind: trash.Document, ObjectID: 1, IsOnline: true, ReplacedAt: time.Now().UTC()}
	if err := app.DB().Create(&was).Error; err != nil {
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
			app.Setup()
			storage := mediaOf(app).Storage()
			trash.UseDefault(true) // somebody has just switched it off
			for title, days := range map[string]int{"a day": 1, "29 days": 29, "31 days": 31} {
				doc := testutil.Stored(t, app.DB(), media.Document{Title: title, Upload: strings.NewReader(title)})
				err := errors.Join(app.DB().Delete(doc).Error, app.DB().Model(&trash.Entry{}).Where("title = ?", title).Update("deleted_at", time.Now().UTC().AddDate(0, 0, -days)).Error)
				if err != nil {
					t.Fatal(err)
				}
			}
			trash.UseDefault(!c.cfg.DisableTrash)
			app.StartJobs()
			slices.Sort(c.left)
			var left, kept []string // a file goes a moment after its entry
			for end := time.Now().Add(10 * time.Second); left == nil || (!slices.Equal(left, c.left) || len(kept) != len(left)) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if err := errors.Join(app.DB().Model(&trash.Entry{}).Pluck("title", &left).Error, app.DB().Model(&media.FormerFile{}).Pluck("kept", &kept).Error); err != nil {
					t.Fatal(err)
				}
				slices.Sort(left)
			}
			if !slices.Equal(left, c.left) {
				t.Errorf("left are %q, want %q", left, c.left)
			}
			if len(kept) != len(c.left) {
				t.Errorf("%d files are remembered", len(kept))
			}
			for _, file := range kept {
				if there, err := storage.Exists(t.Context(), file); !there || err != nil {
					t.Errorf("a file in the trash bin is gone, %v", err)
				}
			}
		})
	}
}

func TestWithoutATrashThingsAreGoneRightAway(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	snippet.RegisterSnippet(&author{})
	defer snippet.ResetSnippets()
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
	doc := testutil.Stored(t, app.DB(), media.Document{Title: "Menu", Upload: strings.NewReader("Fish")})
	ada := testutil.Stored(t, app.DB(), author{Name: "Ada"}) // who has a DeletedAt
	for _, path := range []string{"pages/" + fmt.Sprint(about), "documents/" + fmt.Sprint(doc.ID), "snippets/authors/" + fmt.Sprint(ada.ID)} {
		if w, _ := env.do(t, "DELETE", "/admin/api/"+path, ""); w.Code != http.StatusNoContent {
			t.Errorf("DELETE %s: %d %s", path, w.Code, w.Body)
		}
	}
	var trashed, revisions, authors int64
	if err := errors.Join(app.DB().Table("gotail_trash").Count(&trashed).Error, app.DB().Unscoped().Model(&author{}).Count(&authors).Error,
		app.DB().Table("gotail_revisions").Where("object_id = ?", about).Count(&revisions).Error); err != nil || trashed+revisions+authors != 0 {
		t.Errorf("%d things in the trash, %d revisions and %d authors, %v", trashed, revisions, authors, err)
	}
	if there, _ := mediaOf(app).Storage().Exists(t.Context(), doc.File); there {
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

func TestAPageThatAnotherTableNeedsStays(t *testing.T) {
	for name, rule := range map[string]string{"no rule": "", "RESTRICT": " ON DELETE RESTRICT"} { // SQLite has another error for each
		t.Run(name, func(t *testing.T) { aPageThatAnotherTableNeedsStays(t, rule) })
	}
}

func aPageThatAnotherTableNeedsStays(t *testing.T, rule string) {
	p, env := trashEnv(t, gotail.Config{}, &section{})
	testutil.KeepForeignKeys(t, p.DB())
	news := p.publish(p.home, "news", &section{Intro: "Fish"})
	for _, sql := range []string{"CREATE TABLE bookings (page_id bigint REFERENCES gotail_pages (id)" + rule + ")", fmt.Sprintf("INSERT INTO bookings VALUES (%d)", news.ID)} {
		if err := p.DB().Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	entry := env.must(t, "DELETE", fmt.Sprintf("pages/%d", news.ID), "")["trashed"] // the row stays, and so the booking still refers to it
	for _, slug := range []string{"boats", "quay"} {
		env.must(t, "DELETE", fmt.Sprintf("pages/%d", p.publish(p.home, slug, &section{}).ID), "")
	}
	if code, _ := p.visit("/news"); code != http.StatusNotFound {
		t.Errorf("the deleted page answers %d", code)
	}
	for _, how := range []struct{ method, path, body string }{{"DELETE", fmt.Sprintf("trash/%v", entry), ""}, {"POST", "trash/empty", `{"newest":1000}`}} {
		w, out := env.do(t, how.method, "/admin/api/"+how.path, how.body)
		if w.Code != http.StatusConflict || out["error"] != "“NEWS” stays in the trash bin, because something else still uses it." {
			t.Errorf("%s %s answers %d %v", how.method, how.path, w.Code, out)
		}
	}
	if left := env.must(t, "GET", "trash", "")["all"]; left != 1.0 {
		t.Errorf("%v pages stay in the trash bin", left)
	}
	env.must(t, "POST", fmt.Sprintf("trash/%v/restore", entry), "{}")
	if code, body := p.visit("/news"); code != http.StatusOK {
		t.Errorf("the page answers %d %s", code, body)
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
