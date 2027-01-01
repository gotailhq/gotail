package tests

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/tables"
	"gotail.org/internal/testutil"
)

type oldCar struct {
	page.BasePage `gorm:"embedded"`
	Price         int32
	Color         string `gorm:"size:20"`
	Gone          string
}

type newCar struct {
	page.BasePage `gorm:"embedded"`
	Price         float64
	Color         string    `gorm:"size:200"`
	Built         time.Time `gotail:"date"`
	Weight        float64   `gorm:"type:decimal(8,2)"`
	Volume        float64   `gorm:"precision:10;scale:2"`
	Country       string    `gorm:"type:char(2)"`
	Doors         int       `gorm:"size:16;default:4"`
	Sold          bool      `gorm:"default:false"`
	Note          *string   `gorm:"type:varchar(50);default:'none'"`
}

func (oldCar) ContentType() string { return "cars.CarPage" }

func (oldCar) AllowedParentTypes() []string { return nil }

func (oldCar) AllowedChildTypes() []string { return nil }

func (oldCar) TemplatePath() string { return "" }

func (newCar) ContentType() string { return "cars.CarPage" }

func (newCar) AllowedParentTypes() []string { return nil }

func (newCar) AllowedChildTypes() []string { return nil }

func (newCar) TemplatePath() string { return "" }

type statements struct {
	logger.Interface
	mu  sync.Mutex
	ddl []string
}

func (s *statements) LogMode(logger.LogLevel) logger.Interface { return s }

func (s *statements) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	if sql, _ := fc(); regexp.MustCompile(`(?i)^\s*(create|alter|drop)\b`).MatchString(sql) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ddl = append(s.ddl, sql)
	}
}

func TestPageTypeChangesBetweenStarts(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &oldCar{})
	ctx, pages := context.Background(), page.NewStore(app.DB())
	root, err := pages.GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	car := &oldCar{Price: 5, Color: "red", Gone: "x"}
	car.Title, car.Slug = "Car", "car"
	if err := pages.CreatePage(ctx, root, car); err != nil {
		t.Fatal(err)
	}

	start(t, db, &newCar{})
	var got newCar
	if err := db.Table(page.ViewName("cars.CarPage")).First(&got, car.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Price != 5 || got.Color != "red" || got.Title != "Car" {
		t.Errorf("after the change the view gives %+v", got)
	}
}

type carDealer struct {
	page.BasePage `gorm:"embedded"`
}

func (carDealer) ContentType() string          { return "cars.Dealer" }
func (carDealer) TemplatePath() string         { return "" }
func (carDealer) AllowedParentTypes() []string { return nil }
func (carDealer) AllowedChildTypes() []string  { return nil }

type usedCar struct {
	page.BasePage `gorm:"embedded"`
}

func (usedCar) ContentType() string          { return "cars.UsedCar" }
func (usedCar) TemplatePath() string         { return "templates/car.html" }
func (usedCar) AllowedParentTypes() []string { return []string{"cars.Dealer"} }
func (usedCar) AllowedChildTypes() []string  { return nil }

func TestTheFirstPageIsOfATypeThatFitsThere(t *testing.T) {
	app := start(t, testutil.NewTestDB(t), &usedCar{}, &carDealer{})
	if _, home, err := frontOf(context.Background(), app); err != nil || home.ContentType != "cars.Dealer" {
		t.Errorf("the site starts at %+v, %v", home, err)
	}
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, "cannot be at the top level") {
			t.Errorf("without any such type the start gives %q", got)
		}
	}()
	start(t, testutil.NewTestDB(t), &usedCar{})
}

// The program was ended in the middle of its first start, by somebody who was impatient.
func TestAFirstStartThatWasBrokenOffIsFinishedByTheNext(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &oldCar{})
	for _, sql := range []string{"DELETE FROM gotail_sites", "UPDATE gotail_pages SET live = false, first_published_at = NULL, last_published_at = NULL WHERE slug = 'home'"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	app := start(t, db, &oldCar{})
	if _, home, err := frontOf(context.Background(), app); err != nil || !home.Live {
		t.Errorf("the front page is %+v, %v", home, err)
	}
	if err := db.Exec("UPDATE gotail_pages SET live = false WHERE slug = 'home'").Error; err != nil { // on purpose
		t.Fatal(err)
	}
	app = start(t, db, &oldCar{})
	if _, home, err := frontOf(context.Background(), app); err == nil && home.Live {
		t.Error("a start has published a page that somebody has taken offline")
	}
}

type garage struct {
	page.BasePage `gorm:"embedded"`
}

func (garage) ContentType() string { return "cars.Garage" }

func (garage) AllowedParentTypes() []string { return []string{"cars.Garage"} }

func (garage) AllowedChildTypes() []string { return []string{"cars.CarPgae"} }

func (garage) TemplatePath() string { return "" }

func TestTheLogNamesPageTypesThatAreNotRegistered(t *testing.T) {
	db := testutil.NewTestDB(t)
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	if start(t, db, &oldCar{}); log.Len() > 0 {
		t.Errorf("the first start logs\n%s", &log)
	}
	start(t, db, &garage{})
	got := log.String()
	for _, want := range []string{"type=cars.CarPage pages=1", "type=cars.Garage names=cars.CarPgae"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log says nothing about %s:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 2 {
		t.Errorf("the second start logs %d lines:\n%s", n, got)
	}
}

// byline is a block with an entry of a type that nobody has registered, and a link to a page of such a type.
type byline struct {
	By   snippet.Ref[captain]
	Next *page.Ref[garage]
	Side streamfield.Schema[bylines]
}

type bylines struct{}

func (byline) Type() string                 { return "startup_byline" }
func (byline) TemplatePath() string         { return "" }
func (bylines) Blocks() []streamfield.Block { return []streamfield.Block{blocks.PageChooserBlock{}} }

type shed struct {
	page.BasePage
	Body streamfield.Schema[shedBody]
}

type shedBody struct{}

func (shed) ContentType() string             { return "cars.Shed" }
func (shed) TemplatePath() string            { return "" }
func (shedBody) Blocks() []streamfield.Block { return []streamfield.Block{byline{}} }

func TestTheLogNamesWhatBlocksReferTo(t *testing.T) {
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	start(t, testutil.NewTestDB(t), &shed{})
	for _, want := range []string{"block=tests.shed.Body.startup_byline.by type=captains", "block=tests.shed.Body.startup_byline.next type=cars.Garage"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log says nothing about %s:\n%s", want, &log)
		}
	}
	if n := strings.Count(log.String(), "\n"); n != 2 {
		t.Errorf("the log has %d lines:\n%s", n, &log)
	}
}

func TestPagesTableChangesBetweenStarts(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &oldCar{})
	view := page.ViewName("cars.CarPage")
	db.Exec("DROP VIEW " + view)
	if db.Dialector.Name() == "postgres" {
		db.Exec("ALTER TABLE gotail_pages ALTER COLUMN sort_order TYPE text")
	} else {
		db.Exec("ALTER TABLE gotail_pages DROP COLUMN sort_order")
		db.Exec("ALTER TABLE gotail_pages ADD COLUMN sort_order text NOT NULL DEFAULT '0'")
	}
	if err := page.CreateViews(db); err != nil {
		t.Fatal(err)
	}
	start(t, db, &oldCar{})
	columns, err := db.Migrator().ColumnTypes(&page.BasePage{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range columns {
		if c.Name() == "sort_order" && !strings.Contains(strings.ToLower(c.DatabaseTypeName()), "int") {
			t.Errorf("sort_order is still %s", c.DatabaseTypeName())
		}
	}
	if err := db.Table(view).Find(&[]oldCar{}).Error; err != nil {
		t.Error(err)
	}
}

func TestSecondStartChangesNoTable(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &newCar{})
	seen := &statements{Interface: logger.Discard}
	start(t, db.Session(&gorm.Session{Logger: seen}), &newCar{})
	if len(seen.ddl) > 0 {
		t.Errorf("a second start ran:\n%s", strings.Join(seen.ddl, "\n"))
	}
}

func TestANewerServerAddsColumns(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &e2ePage{})
	if _, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	token := signIn(t, app, "ada@example.com", "secret123")
	own := db.Session(&gorm.Session{})
	own.QueryFields = false // as projects have it
	visit := func(when string) {
		for _, path := range []string{"/", "/admin/api/me", "/admin/api/pages/2", "/admin/api/pages", "/admin/api/users", "/admin/api/sites", "/admin/api/roles"} {
			req := httptest.NewRequest("GET", path, nil)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
			w := httptest.NewRecorder()
			app.Handler().ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("%s, GET %s: %d %.200s", when, path, w.Code, w.Body)
			}
		}
		if err := errors.Join(own.Find(&[]e2ePage{}).Error, app.DB().Find(&[]page.Site{}).Error); err != nil {
			t.Errorf("%s: the project's own queries: %v", when, err)
		}
	}
	visit("before")
	for _, table := range []string{"gotail_pages", page.ExtrasTableName("e2e.E2EPage"), "gotail_users", "gotail_sites", "gotail_sessions", "gotail_roles"} {
		if err := db.Exec("ALTER TABLE " + table + " ADD COLUMN added_later text").Error; err != nil {
			t.Fatal(err)
		}
	}
	if db.Dialector.Name() == "postgres" {
		view, query := page.ViewName("e2e.E2EPage"), ""
		db.Raw("SELECT definition FROM pg_views WHERE viewname = ?", view).Scan(&query)
		if err := db.Exec("CREATE OR REPLACE VIEW " + view + " AS " + strings.Replace(query, "FROM", ", x.added_later FROM", 1)).Error; err != nil {
			t.Fatal(err)
		}
	}
	visit("after")
}

const startURL = "GOTAIL_TEST_START"

// TestStartOneServer is one of the servers of the test below, in a process of its own.
func TestStartOneServer(t *testing.T) {
	url := os.Getenv(startURL)
	if url == "" {
		t.Skip("only used by TestServersStartTogether")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	start(t, db, &e2ePage{}, &newCar{})
}

func TestServersStartTogether(t *testing.T) {
	db := testutil.NewTestDB(t)
	pg, ok := db.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("several servers need PostgreSQL")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			cmd := exec.Command(program, "-test.run", "^TestStartOneServer$")
			cmd.Env = append(os.Environ(), startURL+"="+pg.DSN)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("a server did not start: %v\n%.600s", err, out)
			}
		})
	}
	wg.Wait()
	var paths []string
	db.Model(&page.BasePage{}).Order("path").Pluck("path", &paths)
	var sites int64
	db.Model(&page.Site{}).Count(&sites)
	if !slices.Equal(paths, []string{"root", "root.home"}) || sites != 1 {
		t.Errorf("pages %v and %d sites", paths, sites)
	}
}

func TestOwnViewOnAPageView(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &oldCar{})
	if err := db.Exec("CREATE VIEW cheap_cars AS SELECT id, title FROM " + page.ViewName("cars.CarPage") + " WHERE price < 10").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE VIEW car_prices AS SELECT p.title, x.price FROM gotail_pages p JOIN " + page.ExtrasTableName("cars.CarPage") + " x ON x.base_id = p.id").Error; err != nil {
		t.Fatal(err)
	}
	start(t, db, &oldCar{})
	if db.Dialector.Name() == "postgres" {
		start(t, db, &wideCar{}) // one more field at the end
	}
	for _, query := range []string{"SELECT id, title FROM cheap_cars", "SELECT title, price FROM car_prices"} {
		if err := db.Exec(query).Error; err != nil {
			t.Errorf("the view of the project: %v", err)
		}
	}
}

type wideCar struct {
	page.BasePage `gorm:"embedded"`
	Price         int32
	Color         string `gorm:"size:20"`
	Gone          string
	Width         int
}

func (wideCar) ContentType() string { return "cars.CarPage" }

func (wideCar) AllowedParentTypes() []string { return nil }

func (wideCar) AllowedChildTypes() []string { return nil }

func (wideCar) TemplatePath() string { return "" }

type tableSnippet struct {
	ID    uint
	Table string `gorm:"-"`
}

func (s tableSnippet) TableName() string { return s.Table }

func (tableSnippet) DisplayName() string { return "Things" }

func (tableSnippet) ListFields() []string { return []string{"ID"} }

func (tableSnippet) SearchFields() []string { return nil }

func (tableSnippet) EditFields() []snippet.FieldGroup { return nil }

func (tableSnippet) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

func (tableSnippet) Defaults() map[string]any { return nil }

type tableSetting struct{ ID uint }

func (tableSetting) TableName() string { return "opening_hours" }

func (tableSetting) DisplayName() string { return "Opening hours" }

func (tableSetting) Meta() setting.SettingMeta { return setting.SettingMeta{} }

func (tableSetting) Defaults() map[string]any { return nil }

func TestATableHasOneKindOfContent(t *testing.T) {
	t.Cleanup(func() { snippet.ResetSnippets(); setting.ResetSettings() })
	for _, table := range []string{"gotail_roles", "gotail_documents", "opening_hours", "cars_car_page"} {
		page.ResetPageTypes()
		snippet.ResetSnippets()
		setting.ResetSettings()
		app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey})
		if err != nil {
			t.Fatal(err)
		}
		app.RegisterPageType(&newCar{})
		app.RegisterSetting(&tableSetting{})
		app.RegisterSnippet(&tableSnippet{Table: table})
		func() {
			defer func() {
				if got, want := fmt.Sprint(recover()), fmt.Sprintf("the table %q is used by", table); !strings.Contains(got, want) {
					t.Errorf("a snippet in %s: %s", table, got)
				}
			}()
			app.Setup()
		}()
	}
}

func TestDatabaseInMemory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	app, store, home := newEnvOn(t, db)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 60 {
				w := httptest.NewRecorder()
				app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
				if w.Code != http.StatusOK {
					t.Errorf("a visitor got status %d", w.Code)
					return
				}
			}
		})
	}
	for i := range 20 {
		mkPage(t, store, home, fmt.Sprint("Page ", i), fmt.Sprint("page-", i))
	}
	wg.Wait()
}

type packedPage struct {
	page.BasePage `gorm:"embedded"`
}

func (packedPage) ContentType() string { return "packed.Page" }

func (packedPage) AllowedParentTypes() []string { return nil }

func (packedPage) AllowedChildTypes() []string { return nil }

func (packedPage) TemplatePath() string { return "templates/page.html" }

// Until v0.1.3 the trash bin had the only copy of what was deleted, in a column of its own.
func TestADatabaseThatIsTooOldIsLeftAsItIs(t *testing.T) {
	db := testutil.NewMemoryDB(t)
	if err := db.Exec("CREATE TABLE gotail_trash (id integer PRIMARY KEY, kind text, data text)").Error; err != nil {
		t.Fatal(err)
	}
	_, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey})
	if err == nil || !strings.Contains(err.Error(), "start your site once with v0.1.4") {
		t.Errorf("the program says %v", err)
	}
	if all, err := db.Migrator().GetTables(); err != nil || len(all) != 1 {
		t.Errorf("the tables are %q now (%v)", all, err)
	}
}

var packedFiles = fstest.MapFS{
	"templates/page.html":  {Data: []byte(`{{define "content"}}{{.Title}}{{end}}{{template "base.html" .}}`)},
	"templates/base.html":  {Data: []byte(`<h1>{{block "content" .}}{{end}}</h1>`)},
	"templates/404.html":   {Data: []byte(`nothing at {{.Path}}`)},
	"static/css/style.css": {Data: []byte("body{}")},
}

func TestTheProgramAloneIsEnough(t *testing.T) {
	t.Chdir(t.TempDir())
	gotail.Embed(packedFiles)
	t.Cleanup(func() { gotail.Embed(nil) })
	visitPackedSite(t)
}

func TestWithoutEmbedTheFilesAreReadFromTheDisk(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, packedFiles); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	visitPackedSite(t)
}

func visitPackedSite(t *testing.T) {
	t.Helper()
	db := testutil.NewMemoryDB(t)
	page.ResetPageTypes()
	page.RegisterPageType(&packedPage{})
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()
	for path, want := range map[string]string{"/": "<h1>Home</h1>", "/static/css/style.css": "body{}", "/none": "nothing at /none"} {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if got := w.Body.String(); got != want {
			t.Errorf("%s: %d %q, want %q", path, w.Code, got, want)
		}
	}
}

type textStory struct {
	page.BasePage `gorm:"embedded"`
	Body          richtext.RichText `json:"body"`
	Note          string            `json:"note"`
}

type blockStory struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[storyBlocks] `json:"body"`
	Note          streamfield.Schema[noteBlocks]  `json:"note"`
}

func (textStory) ContentType() string           { return "news.Growing" }
func (textStory) TemplatePath() string          { return "" }
func (textStory) AllowedParentTypes() []string  { return nil }
func (textStory) AllowedChildTypes() []string   { return nil }
func (blockStory) ContentType() string          { return "news.Growing" }
func (blockStory) TemplatePath() string         { return "" }
func (blockStory) AllowedParentTypes() []string { return nil }
func (blockStory) AllowedChildTypes() []string  { return nil }

type storyBlocks struct{}

func (storyBlocks) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.BlockQuoteBlock{}, blocks.RichTextBlock{}}
}

type noteBlocks struct{}

func (noteBlocks) Blocks() []streamfield.Block { return []streamfield.Block{blocks.TextBlock{}} }

func TestATextThatBecomesBlocksIsTheFirstOne(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &textStory{})
	ctx := context.Background()
	_, home, err := frontOf(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	old := &textStory{Body: "<p>One &amp; two</p>", Note: `a "note"`}
	old.Title, old.Slug = "Old", "old"
	if err := pagesOf(app).CreatePage(ctx, home, old); err != nil {
		t.Fatal(err)
	}
	if err := pagesOf(app).Publish(ctx, old); err != nil {
		t.Fatal(err)
	}
	old.Body = "<p>Three</p>"
	if err := pagesOf(app).SavePage(ctx, old); err != nil {
		t.Fatal(err)
	}

	if pool, err := db.DB(); err == nil && db.Dialector.Name() == "postgres" {
		pool.SetMaxIdleConns(0) // a program that starts again has new connections
	}
	for _, way := range []string{"at first", "after an older version of the program was back"} {
		app = start(t, db, &blockStory{})
		var live blockStory
		if err := db.First(&live, old.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got := live.Body.HTML() + "|" + live.Note.HTML(); got != "<p>One &amp; two</p>|a &#34;note&#34;" {
			t.Errorf("%s it reads %s online", way, got)
		}
		draft, err := pagesOf(app).GetDraft(ctx, old.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := draft.(*blockStory).Body.HTML(); got != "<p>Three</p>" {
			t.Errorf("%s the draft reads %s", way, got)
		}
		start(t, db, &textStory{})
	}
}

func TestARouterInFront(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	app := adminApp(t, gotail.Config{})
	front := http.NewServeMux()
	front.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "mine") })
	front.Handle("/admin/", app.Handler())
	go app.RunWith(addr, front)
	for path, want := range map[string]string{"/": "mine", "/?content_type=a&token=b": "mine", "/admin/api/me": `{"error":"authentication required"}` + "\n"} {
		var res *http.Response
		for range 100 {
			if res, err = http.Get("http://" + addr + path); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != want {
			t.Errorf("%s: %d %q, want %q", path, res.StatusCode, body, want)
		}
		wantNoStore := strings.Contains(path, "token=") || strings.HasPrefix(path, "/admin/")
		if wantNoStore != (res.Header.Get("Cache-Control") == "no-store") {
			t.Errorf("%s has the headers %v", path, res.Header)
		}
		// The admin may be open at another address than BaseURL, where such a route is.
		if framed := res.Header.Get("X-Frame-Options"); path != "/admin/api/me" && framed != "" {
			t.Errorf("%s: only %q may show it in a frame", path, framed)
		}
	}
}

func TestThePrintedAddressIsTheBaseURL(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	app := adminApp(t, gotail.Config{BaseURL: "https://example.com/"})
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	screen := os.Stdout
	os.Stdout = write
	go app.Run(addr)
	lines := bufio.NewScanner(read)
	var printed []string
	for lines.Scan() {
		printed = append(printed, lines.Text())
		if strings.HasPrefix(lines.Text(), "Create the first account") { // the last line
			break
		}
	}
	os.Stdout = screen
	if got := strings.Join(printed, "\n"); !strings.Contains(got, "Admin: https://example.com/admin/\n") || !strings.Contains(got, "Create the first account: https://example.com/admin/setup?token=") {
		t.Errorf("the app prints\n%s", got)
	}
}

func TestOwnTablesAreComplete(t *testing.T) {
	page.ResetPageTypes()
	db := testutil.NewTestDB(t)
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	app.Setup()
	there, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	there = slices.DeleteFunc(there, func(name string) bool { return strings.HasPrefix(name, "sqlite_") })
	slices.Sort(there)
	own := tables.Own()
	slices.Sort(own)
	if !slices.Equal(there, own) {
		t.Errorf("the database has %v\nand tables.Own says %v", there, own)
	}
	for _, name := range own {
		if !strings.HasPrefix(name, "gotail_") {
			t.Errorf("another program may have a table %s in the same database", name)
		}
		indexes, err := db.Migrator().GetIndexes(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, index := range indexes {
			if !strings.Contains(index.Name(), "gotail_") {
				t.Errorf("another program may have an index %s in the same database", index.Name())
			}
		}
	}
}

// An older Raspberry Pi has 32 bits, and a number that is too large for them does not compile.
func TestItCompilesFor32BitSystems(t *testing.T) {
	if testing.Short() {
		t.Skip("the first time this compiles everything for another system")
	}
	build := exec.Command("go", "build", "./...")
	build.Dir, build.Env = "..", append(os.Environ(), "GOOS=linux", "GOARCH=arm", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
