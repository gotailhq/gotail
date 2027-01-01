package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/internal/testutil"
)

func TestPageSavesReachTheSearchIndex(t *testing.T) {
	env := newEnv(t)

	w, out := env.do(t, "POST", "/admin/api/pages", `{"parent":"1","content_type":"e2e.E2EPage","title":"Invoice notes","slug":"invoice-notes"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	id := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// An unpublished page is found, as a draft.
	rows := env.search(t, "invoice")
	if len(rows) != 1 || rows[0] != "Invoice notes" {
		t.Fatalf("a newly created page is not findable: %v", rows)
	}
	hits, err := searchOf(env.app).Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Page || hits[0].Live {
		t.Fatalf("an unpublished page hit = %+v, want a page that is not live", hits)
	}

	if w, _ := env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"march paperwork"}`); w.Code != http.StatusOK {
		t.Fatalf("fill the page: %d %s", w.Code, w.Body.String())
	}
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	hits, err = searchOf(env.app).Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Live {
		t.Fatalf("after publishing, the hit = %+v, want live", hits)
	}

	w, _ = env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"a completely different subject"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "subject", "Invoice notes") {
		t.Error("the draft of a live page was indexed")
	}
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish the edit: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "paperwork", "Invoice notes") {
		t.Error("the text a page no longer has still matches it")
	}
	if !env.has(t, "subject", "Invoice notes") {
		t.Error("an edited body was not indexed")
	}

	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/unpublish", ""); w.Code != http.StatusOK {
		t.Fatalf("unpublish: %d %s", w.Code, w.Body.String())
	}
	hits, err = searchOf(env.app).Search(context.Background(), "subject", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}

	if w, _ := env.do(t, "DELETE", "/admin/api/pages/"+id, ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if titles := env.search(t, "subject"); len(titles) != 0 {
		t.Errorf("a deleted page is still findable: %v", titles)
	}
}

func TestPagesSavedOutsideTheAdminAreIndexed(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SiteName: "Search", SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	store := page.NewStore(app.DB())
	ctx := context.Background()
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	p := &e2ePage{}
	p.Title = "Written by the project"
	p.Slug = "by-code"
	p.Body = "a paragraph about aardvarks"
	if err := store.CreatePage(ctx, home, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	hits, err := searchOf(app).Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Title != "Written by the project" || !hits[0].Live {
		t.Fatalf("a page saved through the store was not indexed: %+v", hits)
	}

	obj, err := page.MaterializePage(ctx, app.DB(), p.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Unpublish(ctx, obj); err != nil {
		t.Fatal(err)
	}
	hits, err = searchOf(app).Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}
}

// fakeSearch is a search backend that records what it was asked to do.
type fakeSearch struct {
	mu       sync.Mutex
	indexed  map[string]string // "type/id" -> body
	sites    map[string]uint
	rebuilt  bool
	queries  []string
	answered []search.SearchResult
}

func newFakeSearch(hits ...search.SearchResult) *fakeSearch {
	return &fakeSearch{indexed: map[string]string{}, sites: map[string]uint{}, answered: hits}
}

func (f *fakeSearch) Index(_ context.Context, entries ...search.Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range entries {
		f.indexed[e.Type+"/"+fmt.Sprint(e.ID)] = e.Body
		f.sites[e.Title] = e.Site
	}
	return nil
}

func (f *fakeSearch) Remove(_ context.Context, contentType string, ids ...uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		delete(f.indexed, contentType+"/"+fmt.Sprint(id))
	}
	return nil
}

func (f *fakeSearch) Search(_ context.Context, query string, _ search.SearchOptions) ([]search.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	return f.answered, nil
}

func (f *fakeSearch) Clear(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebuilt = true
	return nil
}

func (f *fakeSearch) indexedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.indexed)
}

func TestCustomSearchBackendIsUsed(t *testing.T) {
	fake := newFakeSearch(search.SearchResult{ContentType: "e2e.E2EPage", ID: 9, Title: "From the backend"})
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if searchOf(app).Backend() != search.SearchBackend(fake) {
		t.Fatal("the app does not answer with the configured search backend")
	}
	if !fake.rebuilt {
		t.Error("Setup did not rebuild through the configured backend")
	}
	before := fake.indexedCount()
	if before == 0 {
		t.Error("Setup indexed nothing through the configured backend")
	}

	if err := searchOf(app).Index(context.Background(), search.Entry{
		Type: "e2e.E2EPage", ID: 9, Title: "From a page", Body: "the body text",
	}); err != nil {
		t.Fatal(err)
	}
	if fake.indexedCount() != before+1 || fake.indexed["e2e.E2EPage/9"] != "the body text" {
		t.Errorf("the backend holds %d entries (%v), want one more", fake.indexedCount(), fake.indexed)
	}

	hits, err := searchOf(app).Search(context.Background(), "anything", search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.queries) != 1 || len(hits) != 1 || hits[0].Title != "From the backend" {
		t.Errorf("queries = %v, hits = %+v", fake.queries, hits)
	}
}

func TestASearchBackendOfAProjectKnowsTheSiteOfAPage(t *testing.T) {
	fake := newFakeSearch()
	project := newProject(t, gotail.Config{BaseURL: "https://land.example", Search: fake}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	ctx := context.Background()
	root, err := pagesOf(project).GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	sea := project.publish(root, "sea", &section{})
	project.publish(sea, "tide", &section{})
	project.publish(project.home, "field", &section{})
	site := page.Site{Hostname: "sea.example", RootPageID: sea.ID}
	if err := project.DB().Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	if err := searchOf(project).AddressesChanged(ctx, root); err != nil {
		t.Fatal(err)
	}
	if fake.sites["TIDE"] != site.ID || fake.sites["FIELD"] == site.ID || fake.sites["FIELD"] == 0 {
		t.Errorf("the pages are on the sites %v, and the new one is %d", fake.sites, site.ID)
	}
}

type optionalPage struct {
	page.BasePage
	Intro *richtext.RichText `json:"intro"`
}

func (optionalPage) ContentType() string { return "e2e.OptionalPage" }

func (optionalPage) AllowedParentTypes() []string { return nil }

func (optionalPage) AllowedChildTypes() []string { return nil }

func (optionalPage) TemplatePath() string { return "" }

func found(t *testing.T, app *gotail.App, query string) []string {
	t.Helper()
	hits, err := searchOf(app).Search(context.Background(), query, search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, h := range hits {
		titles = append(titles, h.Title)
	}
	slices.Sort(titles)
	return titles
}

func TestAnEmptyOptionalRichText(t *testing.T) {
	app := start(t, testutil.NewTestDB(t), &optionalPage{})
	if got := found(t, app, "home"); len(got) != 1 {
		t.Errorf("the home page is found as %v", got)
	}
}

func TestAnUnfinishedIndexIsBuiltAgain(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &e2ePage{})
	db.Exec("DELETE FROM gotail_content_index")
	db.Create(&search.ContentIndex{ContentType: "e2e.E2EPage", ObjectID: 99, Title: "A leftover"})
	if got := found(t, start(t, db, &e2ePage{}), "home"); len(got) != 1 {
		t.Errorf("after the next start the home page is found as %v", got)
	}

	page.ResetPageTypes()
	hooks.Reset()
	page.RegisterPageType(&e2ePage{})
	fake := newFakeSearch()
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close() // or it listens to the signals of the tests that come next
	app.Setup()
	if !fake.rebuilt || fake.indexedCount() != 1 {
		t.Errorf("another backend starts with %v", fake.indexed)
	}
}

// The program may be killed between a change and its entry in the index, and the database may go away there.
func TestTheSearchFindsWhatItHasMissed(t *testing.T) {
	defer hooks.Reset()
	synctest.Test(t, func(t *testing.T) {
		ctx, db := t.Context(), testutil.NewTestDB(t)
		app := start(t, db, &e2ePage{})
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		finds := func(when string, want ...string) {
			t.Helper()
			if got := found(t, app, "harbour"); !slices.Equal(got, want) {
				t.Errorf("%s the search finds %q, want %q", when, got, want)
			}
		}
		_, home, err := frontOf(ctx, app)
		must(err)
		store := page.NewStore(db)
		boats, trains := mkPage(t, store, home, "Harbour boats", "boats"), mkPage(t, store, home, "Harbour trains", "trains")
		rename := func(title string) {
			t.Helper()
			time.Sleep(time.Second)
			p, err := store.GetMaterialized(ctx, boats.ID)
			must(err)
			p.GetBasePage().Title = title
			must(store.Publish(ctx, p))
		}
		finds("At first", "Harbour boats", "Harbour trains")

		must(app.Close())
		hooks.Reset() // so nobody tells the search what follows
		rename("Harbour ships")
		must(store.DeletePage(ctx, trains, false))
		mkPage(t, store, home, "Harbour planes", "planes")
		app = start(t, db, &e2ePage{})
		finds("Before the jobs run", "Harbour planes", "Harbour ships") // because it has counted
		app.StartJobs()
		time.Sleep(time.Second)
		finds("After the next start", "Harbour planes", "Harbour ships")

		rename("Harbour cranes")
		finds("Right after a change", "Harbour cranes", "Harbour planes")
		time.Sleep(time.Second)
		must(db.Exec("UPDATE gotail_pages SET title = 'Harbour ferries', updated_at = ? WHERE id = ?", time.Now(), boats.ID).Error) // which nobody counts
		finds("After a change by SQL", "Harbour cranes", "Harbour planes")
		time.Sleep(time.Hour)
		finds("An hour later", "Harbour ferries", "Harbour planes")
		must(app.Close())
	})
}

type pickySearch struct{ *fakeSearch }

func (p pickySearch) Index(ctx context.Context, entries ...search.Entry) error {
	if slices.ContainsFunc(entries, func(e search.Entry) bool { return e.Title == "Bad" }) {
		return errors.New("refused")
	}
	return p.fakeSearch.Index(ctx, entries...)
}

func TestOneObjectThatCannotBeIndexed(t *testing.T) {
	picky := pickySearch{newFakeSearch()}
	x := search.NewIndexer(page.NewStore(testutil.NewTestDB(t)), picky)
	err := x.Index(context.Background(), search.Entry{Type: "a", ID: 1, Title: "Good"}, search.Entry{Type: "a", ID: 2, Title: "Bad"}, search.Entry{Type: "a", ID: 3, Title: "Fine"})
	if err == nil || picky.indexedCount() != 2 {
		t.Errorf("indexed %v, %v", picky.indexed, err)
	}
}

func TestPagesOfAProjectsOwnTransactionAreFound(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &e2ePage{})
	ctx := context.Background()
	stored, err := page.NewStore(db).GetMaterialized(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	home := stored.(*e2ePage)
	began := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error {
		s := page.NewStore(tx)
		p := &e2ePage{Body: "about zebras"}
		p.Title, p.Slug = "Zoo", "zoo"
		if err := s.CreatePage(ctx, home.GetBasePage(), p); err != nil {
			return err
		}
		home.Body = "about giraffes"
		return s.Publish(ctx, home)
	})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the transaction waited for itself: %s", took)
	}
	if z, g := found(t, app, "zebras"), found(t, app, "giraffes"); len(z) != 1 || len(g) != 1 {
		t.Errorf("found %v and %v", z, g)
	}
	_ = db.Transaction(func(tx *gorm.DB) error {
		home.Body = "about elephants"
		_ = page.NewStore(tx).Publish(ctx, home)
		return errors.New("changed my mind")
	})
	if got := found(t, app, "elephants"); len(got) != 0 {
		t.Errorf("a change that was taken back is found: %v", got)
	}
}

// The handlers of the admin leave it to the signals of a picture or a document to tell the search.
func TestTheSearchHearsWhatEditorsDoWithPicturesAndDocuments(t *testing.T) {
	_, env := trashEnv(t, gotail.Config{ImageModel: &photo{}}, &section{})
	defer hooks.Reset()
	send := func(path, name, content string) (out map[string]any) {
		t.Helper()
		var form bytes.Buffer
		parts := multipart.NewWriter(&form)
		file, err := parts.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.Write([]byte(content))
		if err := errors.Join(err, parts.Close()); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/admin/api/"+path, &form)
		r.Header.Set("Content-Type", parts.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.cookie})
		w := httptest.NewRecorder()
		env.app.Handler().ServeHTTP(w, r)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code >= 300 {
			t.Fatalf("POST %s: %d %s", path, w.Code, w.Body)
		}
		return out
	}
	finds := func(when, word string, want ...string) {
		t.Helper()
		if got := env.search(t, word); !slices.Equal(got, want) {
			t.Errorf("%s, the search finds %q for %s, want %q", when, got, word, want)
		}
	}
	for _, c := range []struct{ kind, path, name, other, ext, content, title string }{
		{"image", "media", "quay", "pier", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, "Crane"},
		{"document", "documents", "menu", "wine", ".txt", "Fish", "Lunch"},
	} {
		at := fmt.Sprint(c.path, "/", send(c.path+"/upload", c.name+c.ext, c.content)[c.kind].(map[string]any)["id"])
		finds("uploaded", c.name, c.name+c.ext)
		env.must(t, "PUT", at, fmt.Sprintf(`{"title":%q}`, c.title))
		finds("with a title", c.title, c.title)
		former := send(at+"/file", c.other+c.ext, c.content)["former"].([]any)[0].(map[string]any)["id"]
		finds("with another file", c.other, c.title)
		finds("with another file", c.name)
		env.must(t, "POST", fmt.Sprint(at, "/former/", former, "/use"), "")
		finds("with the first file again", c.name, c.title)
		finds("with the first file again", c.other)
		entry := env.must(t, "DELETE", at, "")["trashed"]
		finds("in the trash bin", c.title)
		env.must(t, "POST", fmt.Sprintf("trash/%v/restore", entry), "{}")
		finds("restored", c.title, c.title)
	}
}

type footerSetting struct {
	ID     uint
	Footer *string
}

func (footerSetting) TableName() string { return "footers" }

func (footerSetting) DisplayName() string { return "Footer" }

func (footerSetting) Meta() setting.SettingMeta { return setting.SettingMeta{} }

func (footerSetting) Defaults() map[string]any { return nil }

func TestAnEmptiedSettingIsNoLongerFound(t *testing.T) {
	setting.ResetSettings()
	t.Cleanup(setting.ResetSettings)
	setting.RegisterSetting(&footerSetting{})
	env := newEnv(t)
	for i, text := range []string{`{"Footer":"since 1911"}`, `{"Footer":""}`} {
		want := 1 - i
		if w, _ := env.do(t, "PUT", "/admin/api/settings/footers", text); w.Code != 200 {
			t.Fatalf("%s: %d %s", text, w.Code, w.Body)
		}
		if got := env.search(t, "1911"); len(got) != want {
			t.Errorf("after %s the search finds %v", text, got)
		}
	}
}

// sectionPage has no fields of its own.
type sectionPage struct {
	page.BasePage `gorm:"embedded"`
}

func (sectionPage) ContentType() string { return "e2e.SectionPage" }

func (sectionPage) AllowedParentTypes() []string { return nil }

func (sectionPage) AllowedChildTypes() []string { return nil }

func (sectionPage) TemplatePath() string { return e2eTemplatePath }

func TestSearchResultsKnowWhereAPageIsNow(t *testing.T) {
	env := newEnv(t)
	page.RegisterPageType(&sectionPage{})
	send := func(method, path, body string) int {
		t.Helper()
		w, out := env.do(t, method, "/admin/api/"+path, body)
		if w.Code >= 400 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		id, _ := out["id"].(float64)
		return int(id)
	}
	create := func(parent int, title, slug string) int {
		t.Helper()
		return send("POST", "pages", fmt.Sprintf(`{"parent":"%d","content_type":"e2e.SectionPage","title":%q,"slug":%q}`, parent, title, slug))
	}
	url := func(title string) string {
		t.Helper()
		hits, err := searchOf(env.app).Search(context.Background(), title, search.SearchOptions{})
		if err != nil || len(hits) != 1 {
			t.Fatalf("search %q: %+v, %v", title, hits, err)
		}
		return hits[0].URL
	}
	want := func(when, title, want string) {
		t.Helper()
		if got := url(title); got != want {
			t.Errorf("%s, %s is found at %q, want %q", when, title, got, want)
		}
	}

	const home = 2
	news := create(home, "Newsroom", "news")
	year := create(news, "Yearbook", "2026")
	create(year, "Harvest", "harvest")
	want("at first", "Harvest", "/news/2026/harvest")

	send("PUT", fmt.Sprintf("pages/%d", news), `{"title":"Newsroom","slug":"press"}`)
	want("after a rename above it", "Harvest", "/press/2026/harvest")

	send("POST", "pages/bulk", fmt.Sprintf(`{"action":"move","ids":[%d],"parent":%d}`, year, home))
	want("after a move", "Harvest", "/2026/harvest")

	site := send("POST", "sites", fmt.Sprintf(`{"hostname":"year.test","root_page":"%d"}`, year))
	want("on a site of its own", "Harvest", "https://year.test/harvest")
	want("next to another site", "Newsroom", "https://main.test/press")
	send("PUT", fmt.Sprintf("sites/%d", site), fmt.Sprintf(`{"hostname":"2026.test","root_page":"%d"}`, year))
	want("after a new host name", "Harvest", "https://2026.test/harvest")

	if err := searchOf(env.app).Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	want("after a rebuild", "Harvest", "https://2026.test/harvest")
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
	app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey, Search: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.RegisterPageType(&e2ePage{})
	app.Setup()
	if _, err := newSuperuser(app, "ada@example.com", "secret123", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	token := signIn(t, app, "ada@example.com", "secret123")
	req := httptest.NewRequest("GET", "/admin/api/search?q=hom", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"title":"Home"`) || !strings.Contains(w.Body.String(), `"live":true`) {
		t.Errorf("the search answers %d %s", w.Code, w.Body)
	}
}
