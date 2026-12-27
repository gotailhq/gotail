package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	if err := store.UpdateSite(ctx, *site); err != nil {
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
	if err := store.UpdateSite(ctx, *site); err != nil {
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

	site, home, err := first.SiteRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The second app now has its own cached answer.
	if _, root, err := second.SiteRoot(ctx); err != nil || root.ID != home.ID {
		t.Fatalf("second instance root err=%v, want page %d", err, home.ID)
	}

	// A write through a store belonging to neither app.
	store := page.NewStore(db).UseCache(shared)
	other := mkPage(t, store, home, "Other", "other")
	moved := *site
	moved.RootPageID = other.ID
	if err := store.UpdateSite(ctx, moved); err != nil {
		t.Fatal(err)
	}

	if _, root, err := second.SiteRoot(ctx); err != nil || root.ID != other.ID {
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
	_, home, err := first.SiteRoot(ctx)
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
