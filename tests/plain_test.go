package tests

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

// addressOf is where another program finds the database of a test.
func addressOf(t *testing.T, db *gorm.DB) string {
	t.Helper()
	if db.Name() == "postgres" {
		var name string
		if err := db.Raw("SELECT current_database()").Scan(&name).Error; err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(os.Getenv("GOTAIL_TEST_POSTGRES"))
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + name
		return u.String()
	}
	var main struct{ File string }
	if err := db.Raw("PRAGMA database_list").Scan(&main).Error; err != nil {
		t.Fatal(err)
	}
	return main.File
}

// An API can be a program of its own, which has the same models and nothing but gorm.Open. It asks and changes all it wants while the
// site is there, and this test is both.
func TestAnotherProgramHasNothingButGORM(t *testing.T) {
	if address := os.Getenv("GOTAIL_TEST_API"); address != "" {
		theAPI(t, address)
		return
	}
	p := newVoyages(t)
	p.StartJobs()
	db := p.DB()
	if err := db.Create(&captain{Name: "Ada"}).Error; err != nil {
		t.Fatal(err)
	}
	ferry := testutil.Stored(t, p.DB(), media.Image{Title: "Ferry", AltText: "The ferry", OriginalFilename: "ferry.jpg", Upload: bytes.NewReader(jpegOf(t, 800, 500))})
	api := exec.Command(os.Args[0], "-test.run=^TestAnotherProgramHasNothingButGORM$", "-test.v")
	api.Env = append(os.Environ(), "GOTAIL_TEST_API="+addressOf(t, db), fmt.Sprint("GOTAIL_TEST_IMAGE=", ferry.ID))
	said, err := api.CombinedOutput()
	if err != nil {
		t.Fatalf("the API: %v\n%s", err, said)
	}

	shows := func(path, want string) {
		t.Helper()
		if code, body := p.visit(path); code != http.StatusOK || body != want {
			t.Errorf("%s shows %d %q, want %q", path, code, body, want)
		}
	}
	shows("/news/north", "North from Odesa")
	hits, err := searchOf(p).Search(context.Background(), "Odesa", search.SearchOptions{})
	if err != nil || len(hits) != 1 || hits[0].URL != "/news/north" {
		t.Errorf("the search finds %+v, %v", hits, err)
	}
	for line := range strings.Lines(string(said)) { // the site makes a size that only the API has asked for
		path, isImage := strings.CutPrefix(strings.TrimSpace(line), "image ")
		if !isImage {
			continue
		}
		w := httptest.NewRecorder()
		p.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		made, _, err := image.DecodeConfig(w.Body)
		if w.Code != http.StatusOK || err != nil || made.Width != 300 || made.Height != 188 {
			t.Errorf("%s answers %d with %+v, %v", path, w.Code, made, err)
		}
		if code, _ := p.visit(strings.Replace(path, "300", "301", 1)); code != http.StatusNotFound {
			t.Errorf("a size that nobody has asked for answers %d", code)
		}
	}
	if !strings.Contains(string(said), "image /media/") {
		t.Errorf("the API has said\n%s", said)
	}
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var file bytes.Buffer
	if err := jpeg.Encode(&file, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func theAPI(t *testing.T, address string) {
	open := sqlite.Open(address)
	if strings.HasPrefix(address, "postgres") {
		open = postgres.Open(address)
	}
	db, err := gorm.Open(open, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	must := func(r *gorm.DB) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	is := func(what string, got, want any, errs ...error) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) || len(errs) > 0 && errs[0] != nil {
			t.Errorf("%s: %v, want %v (%v)", what, got, want, errs)
		}
	}
	var heard []string
	hooks.AfterPublish(func(_ context.Context, v *voyage) error { heard = append(heard, v.URL()); return nil })

	news := &voyage{BasePage: page.BasePage{Title: "News", PublishedAt: new(time.Now())}}
	must(db.Create(news))
	var cover media.ImageRef
	_, _ = fmt.Sscan(os.Getenv("GOTAIL_TEST_IMAGE"), &cover)
	text := fmt.Sprintf(`<p><a href="page:%d">News</a></p><img src="image:%d">`, news.ID, cover)
	north := &voyage{BasePage: page.BasePage{Title: "North", ParentID: news.ID, PublishedAt: new(time.Now())}, Harbour: "Odesa", Cover: &cover,
		Captain: new(snippet.Ref[captain](1)), Notes: richtext.RichText(text), Back: new(page.Ref[voyage](news.ID))}
	must(db.Create(north))
	is("the signals", heard, "[/news /news/north]")
	theSignalsOfTheAPI(t, db, north)

	var v voyage
	must(db.First(&v, "title = ?", "North"))
	is("URL", v.URL(), "/news/north")
	is("AbsoluteURL, whose start only the site knows", v.AbsoluteURL(), "/news/north")
	parent, err := v.Parent()
	if err != nil || parent == nil {
		t.Fatal(parent, err)
	}
	is("Parent", parent.GetBasePage().Title, "News")
	below, err := news.Children()
	is("Children", len(below), 1, err)
	master, err := v.Captain.Get()
	is("the captain", master.Name, "Ada", err)
	record, err := v.Cover.Get()
	is("the image", record.Base().AltText, "The ferry", err)
	small, err := v.Cover.Rendition("width-300")
	is("its size", fmt.Sprint(small.Width, "x", small.Height), "300x188", err)
	fmt.Println("image", small.URL)
	again, err := v.Cover.URL("width-300")
	is("the same once more", again, small.URL, err)
	if _, err := v.Cover.URL("wide-300"); err == nil {
		t.Error("a size that is none has no error")
	}
	crane := media.Image{Title: "Crane", Upload: bytes.NewReader(jpegOf(t, 80, 50))}
	if err := db.Create(&crane).Error; err == nil || !strings.Contains(err.Error(), "only the program with gotail.New can store") {
		t.Errorf("storing a picture, whose place only the site knows: %v", err)
	}
	if html := string(v.Notes.HTML()); !strings.Contains(html, `href="/news"`) || !strings.Contains(html, `src="/media/`) {
		t.Errorf("the text is %s", html)
	}

	back, err := v.Back.Get()
	if err != nil || back == nil || back.GetBasePage().URL() != "/news" {
		t.Errorf("the page that it refers to is %v, %v", back, err)
	}

	// A page of a type that this program has not used yet is no reason to leave it out without a word.
	page.ResetPageTypes()
	_, err = v.Parent()
	if err == nil || !strings.Contains(err.Error(), "call page.RegisterPageType") {
		t.Errorf("an unknown type: %v", err)
	}
	page.RegisterPageType(&voyage{})
	must(db.First(&v, v.ID))
	page.RegisterPageType(&voyage{}) // and it does not matter whether GORM was faster
	if _, err := v.Parent(); err != nil {
		t.Error(err)
	}
}

// theSignalsOfTheAPI saves something itself before a page is saved, like one in the program of the site.
func theSignalsOfTheAPI(t *testing.T, db *gorm.DB, north *voyage) {
	ok(t, db.AutoMigrate(&jotting{}))
	before := func(ctx context.Context, v *voyage) error {
		return db.WithContext(ctx).Create(&jotting{Text: "before " + v.Title}).Error
	}
	hooks.BeforeSave(func(ctx context.Context, v *voyage) error { return before(ctx, v) })
	ok(t, db.Create(&voyage{BasePage: page.BasePage{Title: "South"}}).Error)
	ok(t, db.Model(&voyage{}).Where("id = ?", north.ID).Update("places", 12).Error)
	var said []string
	ok(t, db.Model(&jotting{}).Order("id").Pluck("text", &said).Error)
	if want := []string{"before South", "before North"}; !slices.Equal(said, want) {
		t.Errorf("the signals have saved %q, want %q", said, want)
	}

	// Somebody else wants to save while a transaction of the API asks its signal. On SQLite that has to wait for its turn, or the page would.
	other := make(chan error, 1)
	before = func(context.Context, *voyage) error {
		go func() { other <- db.Create(&jotting{Text: "meanwhile"}).Error }()
		time.Sleep(100 * time.Millisecond)
		return nil
	}
	ok(t, db.Transaction(func(tx *gorm.DB) error { return tx.Create(&voyage{BasePage: page.BasePage{Title: "East"}}).Error }))
	ok(t, <-other)

	// With a single connection, a signal that asks nothing has nothing to wait for.
	pool, err := db.DB()
	ok(t, err)
	pool.SetMaxOpenConns(1)
	defer pool.SetMaxOpenConns(0)
	before = func(context.Context, *voyage) error { return nil }
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	ok(t, db.WithContext(ctx).Create(&voyage{BasePage: page.BasePage{Title: "West"}}).Error)
}
