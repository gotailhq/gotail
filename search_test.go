package gotail_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
)

// The admin's search box is only as good as the index behind it, and the index
// is only as good as what keeps it current. These tests cover that wiring at the
// level it lives at — the application, not the admin: pages are indexed by the
// page store's own hooks, so a page saved anywhere at all is findable, and a
// start over content that predates search fills the index in.

// searchEnv is an app with an admin account signed in and the admin's API
// reachable, plus the cookie that signs it in.
type searchEnv struct {
	app    *gotail.App
	cookie string
}

func newSearchEnv(t *testing.T) *searchEnv {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", SiteName: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Setup()

	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/admin/api/login",
		strings.NewReader(`{"email":"admin@test.dev","password":"pw-admin"}`))
	req.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(login, req)
	if login.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", login.Code, login.Body.String())
	}
	cookie := ""
	for _, c := range login.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c.Value
		}
	}
	if cookie == "" {
		t.Fatal("sign-in set no session cookie")
	}
	return &searchEnv{app: app, cookie: cookie}
}

// do runs one admin API request and decodes the JSON answer.
func (e *searchEnv) do(t *testing.T, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: e.cookie})
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.app.Handler().ServeHTTP(w, req)
	out := map[string]any{}
	if b := w.Body.Bytes(); len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return w, out
}

// search runs the admin's search endpoint and returns the result titles.
func (e *searchEnv) search(t *testing.T, q string) []string {
	t.Helper()
	w, out := e.do(t, "GET", "/admin/api/search?q="+q, "")
	if w.Code != http.StatusOK {
		t.Fatalf("search %q: %d %s", q, w.Code, w.Body.String())
	}
	rows, _ := out["results"].([]any)
	titles := make([]string, 0, len(rows))
	for _, r := range rows {
		row, _ := r.(map[string]any)
		titles = append(titles, strings.TrimSpace(toString(row["title"])))
	}
	return titles
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

func (e *searchEnv) has(t *testing.T, q, title string) bool {
	t.Helper()
	for _, got := range e.search(t, q) {
		if got == title {
			return true
		}
	}
	return false
}

// TestPageSavesReachTheSearchIndex covers the write path end to end: create,
// edit, unpublish and delete a page through the admin's API, and watch the index
// follow each one — including an unpublished page, which is indexed and marked as
// a draft rather than dropped.
func TestPageSavesReachTheSearchIndex(t *testing.T) {
	env := newSearchEnv(t)

	w, out := env.do(t, "POST", "/admin/api/pages", `{"parent":"1","content_type":"e2e.E2EPage","title":"Invoice notes","slug":"invoice-notes","body":"march paperwork"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	id := strconv.FormatFloat(out["id"].(float64), 'f', -1, 64)

	// Created and unpublished: findable, and it says it is a draft.
	rows := env.search(t, "invoice")
	if len(rows) != 1 || rows[0] != "Invoice notes" {
		t.Fatalf("a newly created page is not findable: %v", rows)
	}
	hits, err := env.app.Search().Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Page || hits[0].Live {
		t.Fatalf("an unpublished page hit = %+v, want a page that is not live", hits)
	}

	// A publish rewrites the row, so the result now says it is live.
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	hits, err = env.app.Search().Search(context.Background(), "invoice", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Live {
		t.Fatalf("after publishing, the hit = %+v, want live", hits)
	}

	// Editing the body replaces the indexed text rather than adding to it.
	w, _ = env.do(t, "PUT", "/admin/api/pages/"+id, `{"title":"Invoice notes","slug":"invoice-notes","body":"a completely different subject"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if env.has(t, "paperwork", "Invoice notes") {
		t.Error("the text a page no longer has still matches it")
	}
	if !env.has(t, "subject", "Invoice notes") {
		t.Error("an edited body was not indexed")
	}

	// Unpublishing keeps the page findable and marks it as a draft again.
	if w, _ := env.do(t, "POST", "/admin/api/pages/"+id+"/unpublish", ""); w.Code != http.StatusOK {
		t.Fatalf("unpublish: %d %s", w.Code, w.Body.String())
	}
	hits, err = env.app.Search().Search(context.Background(), "subject", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}

	// Deleting takes it out of the index.
	if w, _ := env.do(t, "DELETE", "/admin/api/pages/"+id, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if titles := env.search(t, "subject"); len(titles) != 0 {
		t.Errorf("a deleted page is still findable: %v", titles)
	}
}

// TestPagesSavedOutsideTheAdminAreIndexed covers the reason pages need no
// indexing code in the admin: every page write goes through the page store, and
// the store runs hooks, so content written by the project's own code is indexed
// too — and a page taken offline is re-indexed as the draft it now is.
func TestPagesSavedOutsideTheAdminAreIndexed(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})

	app, err := gotail.New(gotail.Config{DatabaseURL: ":memory:", SiteName: "Search"})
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

	// A page created by the project's own code, with the admin never involved.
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
	hits, err := app.Search().Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Title != "Written by the project" || !hits[0].Live {
		t.Fatalf("a page saved through the store was not indexed: %+v", hits)
	}

	// Taking it offline again is mirrored too.
	obj, err := page.MaterializePage(ctx, app.DB(), p.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Unpublish(ctx, obj); err != nil {
		t.Fatal(err)
	}
	hits, err = app.Search().Search(ctx, "aardvarks", search.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Live {
		t.Fatalf("an unpublished page = %+v, want a non-live hit", hits)
	}
}
