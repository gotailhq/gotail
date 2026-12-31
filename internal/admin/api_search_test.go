package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// searchRows returns the results of all sections.
func searchRows(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	sections, ok := out["sections"].([]any)
	if !ok {
		t.Fatalf("response has no sections: %v", out)
	}
	rows := []map[string]any{}
	for _, section := range sections {
		for _, r := range section.(map[string]any)["results"].([]any) {
			rows = append(rows, r.(map[string]any))
		}
	}
	return rows
}

// foundIn lists what a search finds: "images 5: Quay, Ferry; pages 1: Harbour".
func foundIn(t *testing.T, env *testEnv, cookie, query string) string {
	t.Helper()
	_, out := doJSON(t, env, "GET", "/admin/api/search?"+query, cookie, nil)
	var lines []string
	for _, s := range out["sections"].([]any) {
		section := s.(map[string]any)
		lines = append(lines, fmt.Sprintf("%v %v: %s", section["name"], section["count"], strings.Join(rowTitles(searchRows(t, map[string]any{"sections": []any{s}})), ", ")))
	}
	return strings.Join(lines, "; ")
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

// indexed adds something of every kind to the index, which all have the word "invoice" in them.
func indexed(t *testing.T, env *testEnv) {
	t.Helper()
	home := homePageID(t, env)
	notes, draft := createPage(t, env, home, "Invoice notes", "invoice-notes"), createPage(t, env, home, "Invoice draft", "invoice-draft")
	ask(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/publish", notes), nil)
	scan, template := uploadFile(t, env, "/admin/api/media/upload", "Invoice scan", makeJPEG(t, 20, 20)), uploadFile(t, env, "/admin/api/documents/upload", "Invoice template", []byte("paper"))
	err := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db)).Index(t.Context(),
		search.Entry{Type: "test.TestPage", ID: notes, Title: "Invoice notes", Body: "march paperwork", Page: true, Live: true, TypeLabel: "Page"},
		search.Entry{Type: "test.TestPage", ID: draft, Title: "Invoice draft", Body: "unfinished", Page: true, TypeLabel: "Page"},
		search.Entry{Type: search.MediaImageKey, ID: scan, Title: "Invoice scan", TypeLabel: "Image"},
		search.Entry{Type: search.MediaDocumentKey, ID: template, Title: "Invoice template", TypeLabel: "Document"},
		search.Entry{Type: search.SnippetKey("test_authors"), ID: 3, Title: "Ada Lovelace", Body: "wrote invoices", TypeLabel: "Snippet: Authors"},
		search.Entry{Type: "setting:test_site_settings", ID: 1, Title: "Site settings", Body: "invoice address", TypeLabel: "Setting"},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestSearchEndpoint(t *testing.T) {
	env := newEnv(t)
	indexed(t, env)
	rows := searchRows(t, ask(t, env, "GET", "/admin/api/search?q=invoice", nil))
	if len(rows) != 6 {
		t.Fatalf("search found %d rows (%v), want 6", len(rows), rowTitles(rows))
	}
	byTitle := map[string]map[string]any{}
	for _, r := range rows {
		byTitle[fmt.Sprint(r["title"])] = r
	}
	for title, want := range map[string][2]string{
		"Invoice notes":    {"Test page", "/pages/"},
		"Ada Lovelace":     {"Authors", "/snippets/test_authors/3"},
		"Invoice scan":     {"Image", "/media/"},
		"Invoice template": {"Document", "/documents/"},
		"Site settings":    {"Setting", "/settings/test_site_settings"},
	} {
		row, ok := byTitle[title]
		if !ok {
			t.Fatalf("%q was not found; got %v", title, rowTitles(rows))
		}
		if fmt.Sprint(row["type_label"]) != want[0] {
			t.Errorf("%q label = %v, want %q", title, row["type_label"], want[0])
		}
		if url := fmt.Sprint(row["url"]); !strings.HasPrefix(url, want[1]) || strings.HasSuffix(url, "/") {
			t.Errorf("%q url = %v, want %q", title, url, want[1])
		}
	}
	state := func(title string) any { return byTitle[title]["page"].(map[string]any)["live"] }
	if state("Invoice notes") != true || state("Invoice draft") != false {
		t.Errorf("the published page is live: %v, and the draft: %v", state("Invoice notes"), state("Invoice draft"))
	}
	if picture := byTitle["Invoice scan"]["image"].(map[string]any); picture["thumb_url"] == "" {
		t.Errorf("an image comes without a picture: %v", picture)
	}
	if byTitle["Invoice notes"]["snippet"] != "march paperwork" {
		t.Errorf("the excerpt is %q", byTitle["Invoice notes"]["snippet"])
	}
	for _, q := range []string{"%20", "zzzz"} {
		if rows := searchRows(t, ask(t, env, "GET", "/admin/api/search?q="+q, nil)); len(rows) != 0 {
			t.Errorf("a search for %q finds %v", q, rowTitles(rows))
		}
	}
}

func TestTheSectionWithTheBestResultComesFirst(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	err := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db)).Index(t.Context(),
		search.Entry{Type: search.MediaImageKey, ID: uploadFile(t, env, "/admin/api/media/upload", "Harbour at dawn", makeJPEG(t, 20, 20)), Title: "Harbour at dawn"},
		search.Entry{Type: "test.TestPage", ID: createPage(t, env, home, "News from the harbour", "news"), Title: "News from the harbour", Page: true},
		search.Entry{Type: "test.TestPage", ID: createPage(t, env, home, "Ferry", "ferry"), Title: "Ferry", Body: "It leaves the harbour.", Page: true},
		search.Entry{Type: search.SnippetKey("test_authors"), ID: 3, Title: "Ferry", TypeLabel: "Snippet: Authors"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"harbour": "images 1: Harbour at dawn; pages 2: News from the harbour, Ferry",
		"news":    "pages 1: News from the harbour",
		"ferry":   "pages 1: Ferry; snippets 1: Ferry",
		"nothing": "",
	} {
		if got := foundIn(t, env, env.admin, "q="+query); got != want {
			t.Errorf("%s finds %q, want %q", query, got, want)
		}
	}
}

func TestASectionShowsFourResultsOrAll(t *testing.T) {
	env := newEnv(t)
	var entries []search.Entry
	for i := range uint(60) {
		entries = append(entries, search.Entry{Type: search.SnippetKey("test_authors"), ID: i + 1, Title: "Harvest"})
	}
	for i := range uint(6) {
		entries = append(entries, search.Entry{Type: search.MediaDocumentKey, ID: i + 1, Title: "Harvest"})
	}
	if err := search.NewIndexer(page.NewStore(env.db), search.NewSimpleBackend(env.db)).Index(t.Context(), entries...); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string][2]int{"": {4, 4}, "&all=documents": {6, 4}, "&all=snippets&all=documents": {6, 50}, "&all=nothing": {4, 4}} {
		documents, snippets := strings.Repeat(", Harvest", want[0])[2:], strings.Repeat(", Harvest", want[1])[2:]
		// 51 says that there are more than 50.
		if got := foundIn(t, env, env.admin, "q=harvest"+query); got != "documents 6: "+documents+"; snippets 51: "+snippets {
			t.Errorf("%q finds %s", query, got)
		}
	}
}

// A link is not a permission check, so a result the account may not open is not sent.
func TestSearchRespectsPermissions(t *testing.T) {
	env := newEnv(t)
	indexed(t, env)

	// The editor role holds pages, snippets and media, but not settings.
	w, out := doJSON(t, env, "GET", "/admin/api/search?q=invoice", env.editor, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("editor search: %d %s", w.Code, w.Body.String())
	}
	rows := searchRows(t, out)
	for _, want := range []string{"Invoice notes", "Ada Lovelace", "Invoice scan"} {
		if !hasTitle(rows, want) {
			t.Errorf("an editor cannot find %q; got %v", want, rowTitles(rows))
		}
	}
	if hasTitle(rows, "Site settings") {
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
	for _, path := range []string{"?q=invoice", "/opened?at=/pages/1"} {
		if w, _ := doJSON(t, env, "GET", "/admin/api/search"+path, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("an account with no group reached the search API: %d", w.Code)
		}
	}
}

func TestWhatWasOpenedLast(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	harbour := createPage(t, env, home, "Harbour life", "harbour-life")
	deep := createPage(t, env, createPage(t, env, harbour, "Boats", "boats"), "Ferry", "ferry")
	image := uploadFile(t, env, "/admin/api/media/upload", "quay", makeJPEG(t, 20, 20))
	document := uploadFile(t, env, "/admin/api/documents/upload", "menu", []byte("Fish"))
	ada := ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ada"})["id"]
	ask(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/submit", deep), map[string]string{})

	screens := []string{fmt.Sprint("/snippets/test_authors/", ada), fmt.Sprint("/pages/", deep), fmt.Sprint("/media/", image), fmt.Sprint("/documents/", document)}
	opened := func(cookie string, screens ...string) string {
		t.Helper()
		_, out := doJSON(t, env, "GET", "/admin/api/search/opened?"+url.Values{"at": screens}.Encode(), cookie, nil)
		var rows []string
		for _, r := range out["results"].([]any) {
			row := r.(map[string]any)
			line := fmt.Sprintf("%v %v", row["type_label"], row["title"])
			if at, ok := row["page"].(map[string]any); ok {
				line += fmt.Sprintf(" in %v, %v", at["location"], at["review"])
			}
			if picture, ok := row["image"].(map[string]any); ok && picture["thumb_url"] == "" {
				line += " without a picture"
			}
			rows = append(rows, line)
		}
		return strings.Join(rows, "; ")
	}
	const all = "Authors Ada; Test page Ferry in Home › Harbour life › Boats, waiting; Image quay; Document menu"
	if got := opened(env.admin, screens...); got != all {
		t.Errorf("opened last: %s, want %s", got, all)
	}
	if got := opened(env.admin, "/pages/999", "/pages/new", "/pages", "/media/", "/snippets/nothing/1", "/snippets/test_authors/99", "/users/1", "", "/documents/77", screens[3]); got != "Document menu" {
		t.Errorf("of screens that are not there it says %s", got)
	}
	if got := opened(env.admin); got != "" {
		t.Errorf("without a screen it says %s", got)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermSnippetView)
	if got := opened(env.editor, screens...); got != "Authors Ada" {
		t.Errorf("somebody who may only see snippets is told of %s", got)
	}
	throwAway(t, env, env.admin, screens[0][1:])
	throwAway(t, env, env.admin, screens[1][1:])
	throwAway(t, env, env.admin, screens[2][1:])
	if got := opened(env.admin, screens...); got != "Document menu" {
		t.Errorf("after the others were deleted it says %s", got)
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
	entries := []search.Entry{{Type: search.MediaImageKey, ID: uploadFile(t, env, "/admin/api/media/upload", "Harvest photo", makeJPEG(t, 20, 20)), Title: "Harvest photo"}}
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
	const all = "Festival tickets@<nil>, Home@<nil>, Tickets by Ada@<nil>"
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
		"":                           "Festival tickets@Festival, Home@harbour.example, Tickets by Ada@<nil>",
		"&site=99":                   "Festival tickets@Festival, Home@harbour.example, Tickets by Ada@<nil>",
		fmt.Sprint("&site=", first):  "Home@harbour.example, Tickets by Ada@<nil>",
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
	if w.Code != http.StatusOK || out["q"] != strings.Repeat("a", 512) {
		t.Errorf("a query of 513 characters: %d %v, want a 512-character query", w.Code, out)
	}
}
