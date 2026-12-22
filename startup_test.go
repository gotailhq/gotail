package gotail

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/internal/testutil"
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

func (oldCar) ContentType() string          { return "cars.CarPage" }
func (oldCar) AllowedParentTypes() []string { return nil }
func (oldCar) AllowedChildTypes() []string  { return nil }
func (oldCar) TemplatePath() string         { return "" }
func (newCar) ContentType() string          { return "cars.CarPage" }
func (newCar) AllowedParentTypes() []string { return nil }
func (newCar) AllowedChildTypes() []string  { return nil }
func (newCar) TemplatePath() string         { return "" }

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

func start(t *testing.T, db *gorm.DB, types ...page.PageInterface) *App {
	t.Helper()
	page.ResetPageTypes()
	hooks.Reset() // an app of an earlier test would index the pages too
	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range types {
		app.RegisterPageType(p)
	}
	app.Setup()
	return app
}

func TestPageTypeChangesBetweenStarts(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &oldCar{})
	ctx := context.Background()
	root, err := app.pages.GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	car := &oldCar{Price: 5, Color: "red", Gone: "x"}
	car.Title, car.Slug = "Car", "car"
	if err := app.pages.CreatePage(ctx, root, car); err != nil {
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

func TestPagesTableChangesBetweenStarts(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &oldCar{})
	view := page.ViewName("cars.CarPage")
	db.Exec("DROP VIEW " + view)
	if db.Dialector.Name() == "postgres" {
		db.Exec("ALTER TABLE pages ALTER COLUMN sort_order TYPE text")
	} else {
		db.Exec("ALTER TABLE pages DROP COLUMN sort_order")
		db.Exec("ALTER TABLE pages ADD COLUMN sort_order text NOT NULL DEFAULT '0'")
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
	u, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := app.sessions.Create(u.ID, false)
	if err != nil {
		t.Fatal(err)
	}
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
	}
	visit("before")
	for _, table := range []string{"pages", page.ExtrasTableName("e2e.E2EPage"), "users", "sites", "sessions", "roles"} {
		if err := db.Exec("ALTER TABLE " + table + " ADD COLUMN added_later text").Error; err != nil {
			t.Fatal(err)
		}
	}
	visit("after")
}

func TestFullTextSearchInTheAdmin(t *testing.T) {
	db := testutil.NewTestDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("full-text search needs PostgreSQL")
	}
	page.ResetPageTypes()
	backend, err := search.NewPostgresFTSBackend(db, "english")
	if err != nil {
		t.Fatal(err)
	}
	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey, Search: backend})
	if err != nil {
		t.Fatal(err)
	}
	app.RegisterPageType(&e2ePage{})
	app.Setup()
	u, err := app.CreateSuperuser("ada@example.com", "secret123", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := app.sessions.Create(u.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/admin/api/search?q=hom", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"title":"Home"`) || !strings.Contains(w.Body.String(), `"live":true`) {
		t.Errorf("the search answers %d %s", w.Code, w.Body)
	}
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
	if err := db.Exec("CREATE VIEW car_prices AS SELECT p.title, x.price FROM pages p JOIN " + page.ExtrasTableName("cars.CarPage") + " x ON x.base_id = p.id").Error; err != nil {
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

func (wideCar) ContentType() string          { return "cars.CarPage" }
func (wideCar) AllowedParentTypes() []string { return nil }
func (wideCar) AllowedChildTypes() []string  { return nil }
func (wideCar) TemplatePath() string         { return "" }
