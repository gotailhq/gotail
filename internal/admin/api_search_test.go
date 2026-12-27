package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/internal/admin"
	"gotail.org/internal/testutil"
)

func searchRows(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["results"].([]any)
	if !ok {
		t.Fatalf("response has no results array: %v", out)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("result is not an object: %v", r)
		}
		rows = append(rows, m)
	}
	return rows
}

func rowTitles(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprint(r["title"]))
	}
	return out
}

func hasTitle(rows []map[string]any, title string) bool {
	for _, r := range rows {
		if fmt.Sprint(r["title"]) == title {
			return true
		}
	}
	return false
}

func TestSearchEndpoint(t *testing.T) {
	env := newEnv(t)
	indexer := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db))
	ctx := context.Background()

	for _, e := range []search.Entry{
		{Type: "test.TestPage", ID: 11, Title: "Invoice notes", Body: "march paperwork", Page: true, Live: true, TypeLabel: "Page", URL: "/invoice-notes"},
		{Type: search.SnippetKey("test_authors"), ID: 3, Title: "Ada Lovelace", Body: "wrote invoices", TypeLabel: "Snippet: Authors"},
		{Type: search.MediaImageKey, ID: 4, Title: "Invoice scan", Body: "a scanned invoice", TypeLabel: "Image"},
		{Type: search.MediaDocumentKey, ID: 5, Title: "Invoice template", Body: "paperwork", TypeLabel: "Document"},
		{Type: "setting:test_site_settings", ID: 1, Title: "Site settings", Body: "invoice address", TypeLabel: "Setting"},
	} {
		if err := indexer.Index(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := indexer.Index(ctx, search.Entry{Type: "test.TestPage", ID: 12, Title: "Invoice draft", Body: "unfinished", Page: true, Live: false, TypeLabel: "Page"}); err != nil {
		t.Fatal(err)
	}

	w, out := doJSON(t, env, "GET", "/admin/api/search?q=invoice", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	rows := searchRows(t, out)
	if len(rows) != 6 {
		t.Fatalf("search found %d rows (%v), want 6", len(rows), rowTitles(rows))
	}

	byTitle := map[string]map[string]any{}
	for _, r := range rows {
		byTitle[fmt.Sprint(r["title"])] = r
	}
	for title, want := range map[string][2]string{
		"Invoice notes":    {"Page", "/pages/11"},
		"Ada Lovelace":     {"Snippet: Authors", "/snippets/test_authors/3"},
		"Invoice scan":     {"Image", "/media/4"},
		"Invoice template": {"Document", "/documents/5"},
		"Site settings":    {"Setting", "/settings/test_site_settings"},
	} {
		row, ok := byTitle[title]
		if !ok {
			t.Fatalf("%q was not found; got %v", title, rowTitles(rows))
		}
		if fmt.Sprint(row["type_label"]) != want[0] {
			t.Errorf("%q label = %v, want %q", title, row["type_label"], want[0])
		}
		if fmt.Sprint(row["url"]) != want[1] {
			t.Errorf("%q url = %v, want %q", title, row["url"], want[1])
		}
	}
	if fmt.Sprint(byTitle["Invoice notes"]["live"]) != "true" {
		t.Errorf("a published page reports live=%v", byTitle["Invoice notes"]["live"])
	}
	if fmt.Sprint(byTitle["Invoice draft"]["live"]) != "false" {
		t.Errorf("a draft reports live=%v", byTitle["Invoice draft"]["live"])
	}
	if fmt.Sprint(byTitle["Invoice scan"]["live"]) != "true" {
		t.Errorf("a non-page result reports live=%v; the field is only meaningful for pages", byTitle["Invoice scan"]["live"])
	}
	if fmt.Sprint(byTitle["Invoice notes"]["snippet"]) == "" {
		t.Error("a body hit came back without an excerpt")
	}

	w, out = doJSON(t, env, "GET", "/admin/api/search?q=%20", env.admin, nil)
	if w.Code != http.StatusOK || len(searchRows(t, out)) != 0 {
		t.Errorf("blank query: %d %v", w.Code, out)
	}

	w, out = doJSON(t, env, "GET", "/admin/api/search?q=zzzz", env.admin, nil)
	if w.Code != http.StatusOK || len(searchRows(t, out)) != 0 {
		t.Errorf("unmatched query: %d %v", w.Code, out)
	}
}

// A link is not a permission check, so a result the account may not open is not sent.
func TestSearchRespectsPermissions(t *testing.T) {
	env := newEnv(t)
	indexer := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db))
	ctx := context.Background()

	for _, e := range []search.Entry{
		{Type: "test.TestPage", ID: 21, Title: "Invoice notes", Body: "paper", Page: true, Live: true, TypeLabel: "Page"},
		{Type: search.SnippetKey("test_authors"), ID: 3, Title: "Invoice author", Body: "paper", TypeLabel: "Snippet: Authors"},
		{Type: search.MediaImageKey, ID: 4, Title: "Invoice scan", Body: "paper", TypeLabel: "Image"},
		{Type: "setting:test_site_settings", ID: 1, Title: "Invoice settings", Body: "paper", TypeLabel: "Setting"},
	} {
		if err := indexer.Index(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	// The editor role holds pages, snippets and media, but not settings.
	w, out := doJSON(t, env, "GET", "/admin/api/search?q=invoice", env.editor, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("editor search: %d %s", w.Code, w.Body.String())
	}
	rows := searchRows(t, out)
	for _, want := range []string{"Invoice notes", "Invoice author", "Invoice scan"} {
		if !hasTitle(rows, want) {
			t.Errorf("an editor cannot find %q; got %v", want, rowTitles(rows))
		}
	}
	if hasTitle(rows, "Invoice settings") {
		t.Errorf("an editor without settings:view was shown a setting: %v", rowTitles(rows))
	}

	// No group, and not a superuser, who would have every permission.
	plain, err := createAccount(env.db, "plain@test.dev", "pw-plain", "Plain", "User", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := env.sessions.Create(plain.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/search?q=invoice", tok, nil); w.Code != http.StatusForbidden {
		t.Errorf("an account with no group reached the search API: %d", w.Code)
	}

	_, out = doJSON(t, env, "GET", "/admin/api/search?q=invoice", env.admin, nil)
	if rows := searchRows(t, out); len(rows) != 4 {
		t.Errorf("the superuser found %d of 4: %v", len(rows), rowTitles(rows))
	}
}

// The index may still hold rows of a type that is no longer registered.
func TestSearchStaleRowsAreNotOffered(t *testing.T) {
	env := newEnv(t)
	indexer := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db))
	ctx := context.Background()

	for _, e := range []search.Entry{
		{Type: search.SnippetKey("gone_snippets"), ID: 1, Title: "Invoice ghost", Body: "paper", TypeLabel: "Snippet: Gone"},
	} {
		if err := indexer.Index(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	w, out := doJSON(t, env, "GET", "/admin/api/search?q=invoice", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	if rows := searchRows(t, out); len(rows) != 0 {
		t.Errorf("a result for an unregistered type was offered: %v", rowTitles(rows))
	}
}

func TestSearchWithoutIndexer(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &auth.User{})
	if err := auth.Migrate(db); err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewStore(db, testutil.SecretKey, 0)
	enforcer := rbac.NewEnforcer()
	ms := media.NewStore(db, media.NewLocalBackend(t.TempDir()))

	srv := admin.NewServer(admin.Options{DB: db, Sessions: sessions, Enforcer: enforcer, Pages: page.NewStore(db), Media: ms, SiteName: "Test Site"})
	user, err := auth.CreateSuperuser(db, "admin@test.dev", "pw-admin", "Admin", "User")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := sessions.Create(user.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/admin/api/search?q=anything", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tok})
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("search without an indexer = %d, want 404", w.Code)
	}
}

func TestSearchFindsWhatTheAccountMaySee(t *testing.T) {
	env := newEnv(t)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermMediaView)
	entries := []search.Entry{{Type: search.MediaImageKey, ID: 1, Title: "Harvest photo"}}
	for i := range uint(100) {
		entries = append(entries, search.Entry{Type: "test.TestPage", ID: i + 1, Title: fmt.Sprintf("Harvest %d", i), Page: true, Live: true})
	}
	if err := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db)).Index(context.Background(), entries...); err != nil {
		t.Fatal(err)
	}
	_, out := doJSON(t, env, "GET", "/admin/api/search?q=harvest", env.editor, nil)
	if rows := searchRows(t, out); len(rows) != 1 || !hasTitle(rows, "Harvest photo") {
		t.Errorf("somebody who may only see images finds %v", rows)
	}
}

func TestTheSearchOfOneSite(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	store := page.NewStore(env.db)
	root, err := store.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	festival := &testPage{BasePage: page.BasePage{Title: "Festival tickets", Slug: "festival"}}
	if err := store.CreatePage(ctx, root, festival); err != nil {
		t.Fatal(err)
	}
	home := homePageID(t, env)
	index := search.NewIndexer(store, search.NewSimpleBackend(env.db))
	if err := index.Index(ctx,
		search.Entry{Type: "test.TestPage", ID: home, Title: "Tickets", Page: true},
		search.Entry{Type: "test.TestPage", ID: festival.ID, Title: "Festival tickets", Page: true},
		search.Entry{Type: search.SnippetKey("test_authors"), ID: 3, Title: "Tickets by Ada"},
	); err != nil {
		t.Fatal(err)
	}
	found := func(query string) string {
		_, out := doJSON(t, env, "GET", "/admin/api/search?q=tickets"+query, env.admin, nil)
		var rows []string
		for _, row := range searchRows(t, out) {
			rows = append(rows, fmt.Sprintf("%v@%v", row["title"], row["site"]))
		}
		slices.Sort(rows)
		return strings.Join(rows, ", ")
	}
	sites := func(session string) any {
		_, out := doJSON(t, env, "GET", "/admin/api/me", session, nil)
		return out["sites"]
	}
	const all = "Festival tickets@<nil>, Tickets by Ada@<nil>, Tickets@<nil>"
	first := ask(t, env, "POST", "/admin/api/sites", map[string]string{"hostname": "harbour.example", "root_page": fmt.Sprint(home)})["id"]
	if got := found(""); got != all || len(sites(env.admin).([]any)) != 0 {
		t.Errorf("with one site the search finds %s, and there is a choice of %v", got, sites(env.admin))
	}
	ask(t, env, "POST", "/admin/api/sites", map[string]string{"hostname": "www.harbour.example", "root_page": fmt.Sprint(home)})
	if got := found(""); got != all || len(sites(env.admin).([]any)) != 0 {
		t.Errorf("with two names for one site the search finds %s, and there is a choice of %v", got, sites(env.admin))
	}

	second := ask(t, env, "POST", "/admin/api/sites", map[string]string{"hostname": "festival.example", "site_name": "Festival", "root_page": fmt.Sprint(festival.ID)})["id"]
	for query, want := range map[string]string{
		"":                           "Festival tickets@Festival, Tickets by Ada@<nil>, Tickets@harbour.example",
		"&site=99":                   "Festival tickets@Festival, Tickets by Ada@<nil>, Tickets@harbour.example",
		fmt.Sprint("&site=", first):  "Tickets by Ada@<nil>, Tickets@harbour.example",
		fmt.Sprint("&site=", second): "Festival tickets@Festival, Tickets by Ada@<nil>",
	} {
		if got := found(query); got != want {
			t.Errorf("%q finds %s, want %s", query, got, want)
		}
	}
	if got, want := fmt.Sprint(sites(env.admin)), fmt.Sprintf("[map[id:%v name:harbour.example] map[id:%v name:Festival]]", first, second); got != want {
		t.Errorf("the choice is %s, want %s", got, want)
	}
	ask(t, env, "PUT", fmt.Sprint("/admin/api/sites/", first), map[string]string{"hostname": "harbour.example", "site_name": "Festival", "root_page": fmt.Sprint(home)})
	if got, want := fmt.Sprint(sites(env.admin)), fmt.Sprintf("[map[id:%v name:harbour.example] map[id:%v name:festival.example]]", first, second); got != want {
		t.Errorf("with one name for two sites the choice is %s, want %s", got, want)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermSnippetView)
	if got := sites(env.editor).([]any); len(got) != 0 {
		t.Errorf("somebody who may not see pages can choose from %v", got)
	}
}

func TestSearchTextIsBounded(t *testing.T) {
	env := newEnv(t)
	w, out := doJSON(t, env, "GET", "/admin/api/search?q="+strings.Repeat("a", 513), env.admin, nil)
	if w.Code != http.StatusOK || fmt.Sprint(out["q"]) != strings.Repeat("a", 512) {
		t.Errorf("a query of 513 characters: %d %v, want a 512-character query", w.Code, out)
	}
}
