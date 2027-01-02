package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

func newCacheEnv(t *testing.T) (*gotail.App, *page.Store, *page.BasePage) {
	t.Helper()
	return newEnvOn(t, testutil.NewMemoryDB(t))
}

// newEnvOn returns an app on db, a store and the page the default site points at.
func newEnvOn(t *testing.T, db *gorm.DB) (*gotail.App, *page.Store, *page.BasePage) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey, SiteName: "Cache"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()

	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	siteHome, err := store.GetPage(context.Background(), site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}
	return app, store, siteHome
}

func TestPageURLReflectsSiteChange(t *testing.T) {
	_, store, home := newCacheEnv(t)
	ctx := context.Background()
	other := mkPage(t, store, home, "Other", "other")

	// Prime the cache.
	if got := other.URL(); got != "/other" {
		t.Fatalf("initial URL = %q, want /other", got)
	}

	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = other.ID
	if err := store.DB().Save(site).Error; err != nil {
		t.Fatal(err)
	}

	reloaded, err := store.GetPage(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.URL(); got != "/" {
		t.Errorf("URL after re-pointing the default site = %q, want / â€” the "+
			"cached site was not invalidated", got)
	}
}

func TestServingReflectsSiteChange(t *testing.T) {
	app, store, home := newCacheEnv(t)
	ctx := context.Background()

	section := mkPage(t, store, home, "Section", "section")

	get := func(path string) int {
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}

	// Warm the site cache through a real request.
	if code := get("/section"); code != http.StatusOK {
		t.Fatalf("GET /section = %d, want 200", code)
	}

	// The section becomes the site's root: it serves "/" and no longer /section.
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = section.ID
	if err := store.DB().Save(site).Error; err != nil {
		t.Fatal(err)
	}

	if code := get("/"); code != http.StatusOK {
		t.Errorf("GET / = %d after re-pointing the site, want 200", code)
	}
	if code := get("/section"); code == http.StatusOK {
		t.Errorf("GET /section still serves after the site root moved to it")
	}
}

func TestSiteChangeReachesAnotherInstance(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	db := testutil.NewMemoryDB(t)
	shared := cache.NewMemory()
	ctx := context.Background()

	newApp := func() *gotail.App {
		t.Helper()
		app, err := gotail.New(gotail.Config{DB: db, Cache: shared, SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app
	}
	first, second := newApp(), newApp()

	site, home, err := frontOf(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	// The second app now has its own cached answer.
	if _, root, err := frontOf(ctx, second); err != nil || root.ID != home.ID {
		t.Fatalf("second instance root err=%v, want page %d", err, home.ID)
	}

	// A write through a store belonging to neither app.
	store := page.NewStore(db).UseCache(shared)
	other := mkPage(t, store, home, "Other", "other")
	moved := *site
	moved.RootPageID = other.ID
	if err := store.DB().Save(&moved).Error; err != nil {
		t.Fatal(err)
	}

	if _, root, err := frontOf(ctx, second); err != nil || root.ID != other.ID {
		t.Errorf("second instance root err=%v, want page %d: the shared counter did not reach it", err, other.ID)
	}
}

func TestRenderedPageIsCachedAcrossInstances(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	db := testutil.NewMemoryDB(t)
	shared := cache.NewMemory()
	ctx := context.Background()

	newApp := func() *gotail.App {
		t.Helper()
		app, err := gotail.New(gotail.Config{DB: db, Cache: shared, SecretKey: testutil.SecretKey, SiteName: "Cache"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app
	}
	first, second := newApp(), newApp()

	store := page.NewStore(db).UseCache(shared)
	_, home, err := frontOf(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	other := mkPage(t, store, home, "Other", "other")
	path := "/" + other.Slug

	serve := func() (int, string) {
		w := httptest.NewRecorder()
		second.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code, w.Body.String()
	}

	code, body := serve()
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, code)
	}
	rendered := shared.Size()
	if rendered == 0 {
		t.Fatal("the rendered page was not cached")
	}

	code, again := serve()
	if code != http.StatusOK || again != body {
		t.Fatalf("GET %s = %d %q, want the cached body", path, code, again)
	}
	if shared.Size() != rendered {
		t.Errorf("the second request stored %d entries, want the %d already there", shared.Size(), rendered)
	}

	time.Sleep(20 * time.Millisecond) // a page is kept by the time of its last change, and the clock of Windows moves in steps
	if err := db.Model(&page.BasePage{}).Where("id = ?", other.ID).Update("title", "Renamed").Error; err != nil {
		t.Fatal(err)
	}
	if code, _ = serve(); code != http.StatusOK {
		t.Fatalf("GET %s after the edit = %d, want 200", path, code)
	}
	if shared.Size() <= rendered {
		t.Error("a page edit did not make the page be rendered again")
	}
}

// The second server has just read the author when the first one changes her name.
func TestAnotherServerShowsAChangeAtOnce(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	shared := cache.NewMemory()
	first := newProject(t, gotail.Config{Cache: shared}, map[string]string{"article.html": `by {{.Author.Get.Name}}`}, &article{})
	ada := author{Name: "Ada"}
	if err := first.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"one", "two"} {
		first.publish(first.home, slug, &article{Author: snippet.Ref[author](ada.ID)})
	}

	db, err := gorm.Open(first.DB().Dialector, &gorm.Config{Logger: first.DB().Logger})
	if err != nil {
		t.Fatal(err)
	}
	if pool, err := db.DB(); err == nil {
		t.Cleanup(func() { pool.Close() })
	}
	app, err := gotail.New(gotail.Config{DB: db, Cache: shared, SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.Setup()
	second := &project{App: app, t: t}
	for i, path := range []string{"/one", "/two", "/one"} {
		want := fmt.Sprint("Ada ", i)
		if err := first.DB().Model(&ada).Update("name", want).Error; err != nil {
			t.Fatal(err)
		}
		first.ReloadSite()
		if code, body := second.visit(path); code != 200 || body != "by "+want {
			t.Errorf("the second server answers %d %q, want %q", code, body, "by "+want)
		}
	}
}

// bearings is a page that asks in GetContext where it is.
type bearings struct{ page.BasePage }

func (bearings) ContentType() string          { return "news.Bearings" }
func (bearings) TemplatePath() string         { return "templates/bearings.html" }
func (bearings) AllowedParentTypes() []string { return nil }
func (bearings) AllowedChildTypes() []string  { return nil }

func (bearings) GetContext(request *gotail.Request) (any, error) { return request.Site().SiteName, nil }

// Somebody gives the site another name while a visitor is on the way to a page.
func TestAPageWithTheOldNameOfTheSiteIsNotKept(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"bearings.html": `{{.}}`}, &bearings{})
	p.visit("/")
	p.ReloadSite()
	site, _, err := frontOf(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	renamed := false
	err = p.DB().Callback().Query().Before("gorm:query").Register("test:rename", func(db *gorm.DB) {
		if db.Statement.Table == site.TableName() || renamed {
			return // the site is read first
		}
		renamed, site.SiteName = true, "Harbour"
		if err := p.DB().Save(site).Error; err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	p.visit("/")
	if _, got := p.visit("/"); got != "Harbour" || !renamed {
		t.Errorf("the next visitor is on %q, want Harbour", got)
	}
}

var storyTemplate string

type storyPage struct {
	page.BasePage
	Text  richtext.RichText `json:"text"`
	Cover *media.ImageRef   `json:"cover"`
}

func (storyPage) ContentType() string { return "e2e.StoryPage" }

func (storyPage) AllowedParentTypes() []string { return nil }

func (storyPage) AllowedChildTypes() []string { return nil }

func (storyPage) TemplatePath() string { return storyTemplate }

func newStories(t *testing.T, template string) *testEnv {
	t.Helper()
	storyTemplate = filepath.Join(t.TempDir(), "story.html")
	if err := os.WriteFile(storyTemplate, []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	return newEnv(t, &storyPage{})
}

func TestVisitorsSeeAChangeOfTheLibraryAtOnce(t *testing.T) {
	env := newStories(t, `{{.Cover.HTML}}`)
	if err := env.app.DB().Create(&media.Image{Title: "Crane", File: "crane.png", AltText: "A crane"}).Error; err != nil {
		t.Fatal(err)
	}
	env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.StoryPage","title":"Story","slug":"story"}`)
	env.must(t, "PUT", "pages/3", `{"title":"Story","slug":"story","text":"x","cover":"1"}`)
	env.must(t, "POST", "pages/3/publish", "")
	for _, alt := range []string{"A crane", "A crane at dawn"} {
		env.must(t, "PUT", "media/1", fmt.Sprintf(`{"title":"Crane","alt_text":%q}`, alt))
		if got, want := visit(env.app, "/story").Body.String(), fmt.Sprintf(`<img src="/media/crane.png" alt="%s">`, alt); got != want {
			t.Errorf("the page shows %s, want %s", got, want)
		}
	}
}

// teamPage shows who has an account.
type teamPage struct{ page.BasePage }

func (teamPage) ContentType() string          { return "e2e.TeamPage" }
func (teamPage) AllowedParentTypes() []string { return nil }
func (teamPage) AllowedChildTypes() []string  { return nil }
func (teamPage) TemplatePath() string         { return storyTemplate }

func (teamPage) GetContext(request *gotail.Request) (any, error) {
	var accounts []auth.User
	err := request.DB().Order("id").Find(&accounts).Error
	return accounts, err
}

func TestVisitorsSeeAChangeOfAnAccountAtOnce(t *testing.T) {
	storyTemplate = filepath.Join(t.TempDir(), "team.html")
	if err := os.WriteFile(storyTemplate, []byte("{{range .}}{{.FirstName}} {{end}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, &teamPage{})
	env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.TeamPage","title":"Team","slug":"team"}`)
	env.must(t, "POST", "pages/3/publish", "")
	shows := func(want string) {
		t.Helper()
		if got := visit(env.app, "/team").Body.String(); got != want {
			t.Errorf("the page shows %q, want %q", got, want)
		}
	}
	shows("Admin ")
	id := env.must(t, "POST", "users", `{"email":"yann@harbour.example","first_name":"Yann","password":"nets-and-ropes-2026"}`)["id"]
	shows("Admin Yann ")
	env.must(t, "PUT", fmt.Sprintf("users/%v", id), `{"email":"yann@harbour.example","first_name":"Ines"}`)
	shows("Admin Ines ")
	env.must(t, "DELETE", fmt.Sprintf("users/%v", id), "")
	shows("Admin ")
}

func TestAnEditedTemplateShowsInAPageThatIsKept(t *testing.T) {
	const file = "templates/article.html"
	project := newProject(t, gotail.Config{}, map[string]string{"article.html": "before"}, &article{})
	project.publish(project.home, "one", &article{})
	for i, want := range []string{"before", "before", "after the edit"} {
		if i == 2 {
			if err := errors.Join(os.WriteFile(file, []byte(want), 0o644), os.Chtimes(file, time.Now(), time.Now().Add(time.Hour))); err != nil {
				t.Fatal(err)
			}
		}
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/one", nil))
		if got := w.Body.String(); got != want || w.Header().Get("Content-Length") != fmt.Sprint(len(want)) {
			t.Errorf("visit %d shows %q in %s bytes, want %q", i+1, got, w.Header().Get("Content-Length"), want)
		}
	}
}

// notice has a method that does not look whether the database has answered.
type notice struct {
	page.BasePage
	Cover  media.ImageRef      `json:"cover"`
	Plan   media.DocumentRef   `json:"plan"`
	Author snippet.Ref[author] `json:"author"`
	Text   richtext.RichText   `json:"text"`
}

func (notice) ContentType() string          { return "news.Notice" }
func (notice) TemplatePath() string         { return "templates/notice.html" }
func (notice) AllowedParentTypes() []string { return nil }
func (notice) AllowedChildTypes() []string  { return nil }

type noticeContext struct {
	notice
	Harbours []string
}

func (n notice) GetContext(request *gotail.Request) (any, error) {
	context := noticeContext{notice: n}
	request.DB().Table("harbours").Order("name").Pluck("name", &context.Harbours)
	_ = request.DB().Where("name = ?", "Nobody").First(&author{}) // which there is not
	return context, nil
}

func newNotices(t *testing.T) *project {
	t.Helper()
	snippet.ResetSnippets()
	t.Cleanup(snippet.ResetSnippets)
	snippet.RegisterSnippet(&author{})
	made := 0
	p := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"made": func() int { made++; return made }}}, map[string]string{
		"notice.html":           `{{.Cover.HTML}} {{.Plan.HTML}} {{.Author.HTML}} {{.Text.HTML}} {{.Harbours}}, made {{made}} times`,
		"snippets/authors.html": `by {{.Name}}`,
	}, &notice{})
	for _, row := range []any{&media.Image{Title: "Crane", File: "crane.png"}, &media.Document{Title: "Plan", File: "plan.pdf"}, &author{Name: "Ada"}} {
		if err := p.DB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(p.DB().Exec("CREATE TABLE harbours (name text)").Error, p.DB().Exec("INSERT INTO harbours VALUES ('Hull')").Error); err != nil {
		t.Fatal(err)
	}
	return p
}

// The database goes away for a moment while a page is being made.
func TestAPageThatLacksSomethingIsNotKept(t *testing.T) {
	var logged bytes.Buffer
	defer captureDefaultLog(&logged)()
	p := newNotices(t)
	p.publish(p.home, "ferry", &notice{Cover: 1, Plan: 1, Author: 1, Text: `<p>A <a href="document:1">plan</a></p>`})
	const whole = `<img src="/media/crane.png" alt=""> <a class="document-link" href="/media/plan.pdf">Plan</a> by Ada <p>A <a href="/media/plan.pdf">plan</a></p> [Hull], made %d times`
	rename := func(from, to string) {
		t.Helper()
		if err := p.DB().Exec("ALTER TABLE " + from + " RENAME TO " + to).Error; err != nil {
			t.Fatal(err)
		}
	}
	made := 0
	for _, table := range []string{"gotail_images", "gotail_documents", "authors", "harbours"} {
		p.ReloadSite()
		rename(table, "away")
		code, half := p.visit("/ferry")
		rename("away", table)
		made++
		if code != http.StatusOK || half == fmt.Sprintf(whole, made) {
			t.Errorf("without %s the page is %d %s", table, code, half)
		}
		if said := logged.String(); !strings.Contains(said, "not kept") || !strings.Contains(said, "path=/ferry") || !strings.Contains(said, table) {
			t.Errorf("without %s the log says %q", table, said)
		}
		logged.Reset()
		made++
		for range 2 { // the second one gets what is kept
			if _, again := p.visit("/ferry"); again != fmt.Sprintf(whole, made) {
				t.Errorf("once %s is back, the page is\n%s, want\n%s", table, again, fmt.Sprintf(whole, made))
			}
		}
	}
}

func TestAPageIsKeptWhenAnotherServerMakesItsPictureAtTheSameMoment(t *testing.T) {
	var logged bytes.Buffer
	defer captureDefaultLog(&logged)()
	made := 0
	p := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"made": func() int { made++; return made }}},
		map[string]string{"gallery.html": `{{.Cover.URL "width-10"}}, made {{made}} times`}, &gallery{})
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	picture := testutil.Stored(t, p.DB(), media.Image{Title: "Crane", OriginalFilename: "crane.png", Upload: &file})
	p.publish(p.home, "crane", &gallery{Cover: media.ImageRef(picture.ID)})
	isFirst := true
	err := p.DB().Callback().Create().Before("gorm:create").Register("test:faster", func(db *gorm.DB) {
		if copied, ok := db.Statement.Dest.(*media.StoredRendition); ok && isFirst {
			isFirst = false
			theirs := *copied
			theirs.File = "images/renditions/theirs.png"
			if err := p.DB().Create(&theirs).Error; err != nil {
				t.Error(err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, got := p.visit("/crane"); got != "/media/images/renditions/theirs.png, made 1 times" {
			t.Errorf("the page is %q", got)
		}
	}
	if logged.Len() > 0 {
		t.Errorf("the log says %s", &logged)
	}
}

func TestAPageWithoutAPictureThatIsGoneIsKept(t *testing.T) {
	p := newNotices(t)
	p.publish(p.home, "ferry", &notice{Cover: 99, Plan: 99, Author: 99, Text: `<p><img src="image:99">A <a href="page:99">plan</a></p>`})
	for range 2 {
		if _, got := p.visit("/ferry"); got != "   <p>A plan</p> [Hull], made 1 times" {
			t.Errorf("the page is %q", got)
		}
	}
}

// longList is a page that takes a while to make. For somebody it is another one than for everybody else.
type longList struct {
	page.BasePage `gorm:"embedded"`
	IsOwn         bool `json:"is_own"`
}

var made struct {
	sync.Mutex
	now, most, all int
}

func (longList) ContentType() string          { return "news.LongList" }
func (longList) TemplatePath() string         { return "templates/list.html" }
func (longList) AllowedParentTypes() []string { return nil }
func (longList) AllowedChildTypes() []string  { return nil }

func (l *longList) GetContext(request *gotail.Request) (any, error) {
	if l.IsOwn {
		request.HTTP()
	}
	made.Lock()
	made.now, made.all = made.now+1, made.all+1
	made.most = max(made.most, made.now)
	made.Unlock()
	time.Sleep(50 * time.Millisecond)
	made.Lock()
	defer made.Unlock()
	made.now--
	return l, nil
}

// Every change of the site ends what is kept, and on a busy one many visitors come at that moment.
func TestManyVisitorsAtOnceMakeAPageOnce(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"list.html": `{{.Title}}`}, &longList{})
	project.publish(project.home, "all", &longList{})
	project.publish(project.home, "own", &longList{IsOwn: true})
	visitAll := func(path, want string) (all, most int) {
		t.Helper()
		made.all, made.most = 0, 0
		var visitors sync.WaitGroup
		for range 30 {
			visitors.Go(func() {
				if code, body := project.visit(path); code != 200 || body != want {
					t.Errorf("%s answers %d %s", path, code, body)
				}
			})
		}
		visitors.Wait()
		return made.all, made.most
	}
	for range 2 {
		if all, _ := visitAll("/all", "ALL"); all != 1 {
			t.Errorf("30 visitors at the same moment made a page %d times", all)
		}
		project.ReloadSite()
	}
	visitAll("/own", "OWN")
	if all, most := visitAll("/own", "OWN"); all != 30 || most < 10 {
		t.Errorf("a page of each visitor was made %d times, and %d at once: they wait for each other", all, most)
	}
}
