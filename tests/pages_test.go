package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

// Drives a draft through the admin's API and watches what a visitor gets.
func TestDraftStaysOffThePublicSite(t *testing.T) {
	env := newEnv(t)
	_, root, err := env.app.SiteRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	api := fmt.Sprintf("/admin/api/pages/%d", root.ID)
	call := func(method, path, body string) map[string]any {
		t.Helper()
		w, out := env.do(t, method, path, body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return out
	}
	visitorSees := func(step, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		env.app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: a visitor gets %d %q, want %q", step, w.Code, w.Body.String(), want)
		}
		hits, err := env.app.Search().Search(context.Background(), want, search.SearchOptions{Limit: 5})
		if err != nil || len(hits) != 1 {
			t.Errorf("%s: searching %q found %+v, error %v", step, want, hits, err)
		}
	}
	editorSees := func(step, want string) {
		t.Helper()
		out := call("GET", api, "")
		if fields := fmt.Sprint(out["fields"]); !strings.Contains(fields, want) {
			t.Errorf("%s: the editor does not show %q: %s", step, want, fields)
		}
	}

	call("PUT", api, `{"title":"First","slug":"home","body":"firstbody"}`)
	call("POST", api+"/publish", "")
	visitorSees("published", "firstbody")

	call("PUT", api, `{"title":"Second","slug":"start","body":"secondbody"}`)
	visitorSees("draft saved", "firstbody")
	editorSees("draft saved", "secondbody")
	if hits, _ := env.app.Search().Search(context.Background(), "secondbody", search.SearchOptions{Limit: 5}); len(hits) != 0 {
		t.Errorf("the draft can be found by searching: %+v", hits)
	}

	call("POST", api+"/publish", "")
	visitorSees("draft published", "secondbody")

	revisions := call("GET", api+"/revisions", "")["rows"].([]any)
	first := ""
	for _, r := range revisions {
		id := fmt.Sprint(r.(map[string]any)["id"])
		if d := call("GET", api+"/revisions/diff?from=current&to="+id, ""); strings.Contains(fmt.Sprint(d["changes"]), "firstbody") {
			first = id
		}
	}
	call("POST", api+"/revisions/"+first+"/restore", "")
	visitorSees("old revision restored", "secondbody")
	editorSees("old revision restored", "firstbody")
	call("POST", api+"/publish", "")
	visitorSees("restored revision published", "firstbody")
}

type blocksBody struct{}

func (blocksBody) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.BlockQuoteBlock{}}
}

type blocksPage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[blocksBody] `json:"body"`
}

func (blocksPage) ContentType() string { return "e2e.BlocksPage" }

func (blocksPage) AllowedParentTypes() []string { return nil }

func (blocksPage) AllowedChildTypes() []string { return nil }

func (blocksPage) TemplatePath() string { return blocksTemplatePath }

var blocksTemplatePath string

func TestSavedBlocksReachThePublicPage(t *testing.T) {
	blocksTemplatePath = filepath.Join(t.TempDir(), "blocks.html")
	if err := os.WriteFile(blocksTemplatePath, []byte(`<main>{{.Body.HTML}}</main>`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, &blocksPage{})
	_, home, err := env.app.SiteRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w, out := env.do(t, "POST", "/admin/api/pages",
		fmt.Sprintf(`{"parent":"%d","content_type":"e2e.BlocksPage","title":"Blocks","slug":"blocks"}`, home.ID))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	api := fmt.Sprint("/admin/api/pages/", out["id"])

	_, out = env.do(t, "GET", api, "")
	offered := ""
	for _, raw := range out["fields"].([]any) {
		if f := raw.(map[string]any); f["name"] == "body" {
			offered = toString(f["kind"])
			for _, b := range f["allowed_blocks"].([]any) {
				offered += " " + toString(b.(map[string]any)["type"])
			}
		}
	}
	if offered != "stream rich_text block_quote" {
		t.Errorf("the body is offered as %q", offered)
	}

	save := func(items string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"title": "Blocks", "slug": "blocks", "body": `{"items":[` + items + `]}`})
		return env.do(t, "PUT", api, string(body))
	}
	if w, _ := save(`{"type":"block_quote","value":{"content":"A quote","citation":"Ada"}},{"type":"rich_text","value":{"html":"<p>Some <b>bold</b> text</p>"}}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	for _, blockType := range []string{"no_such_block", "char"} {
		if w, out := save(`{"type":"` + blockType + `","value":{"value":"x"}}`); w.Code != http.StatusBadRequest || fmt.Sprint(out["fields"]) != "[body]" {
			t.Errorf("a %s block: %d %s, want 400 blaming body", blockType, w.Code, w.Body.String())
		}
	}
	if w, _ := env.do(t, "POST", api+"/publish", ""); w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	env.app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/blocks", nil))
	quote, text, _ := strings.Cut(w.Body.String(), "Some <b>bold</b> text")
	if w.Code != http.StatusOK || !strings.Contains(quote, "A quote") || text == "" {
		t.Errorf("a visitor gets %d %q, want the quote and then the text", w.Code, w.Body.String())
	}
}

func TestChooserResolversAreInstalled(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted
	page.RegisterPageType(&apiOnlyPage{}) // not templated: content with no URL
	defer streamfield.SetDefaultResolvers(streamfield.Resolvers{})

	app, err := gotail.New(gotail.Config{SecretKey: testutil.SecretKey, DB: testutil.NewMemoryDB(t), SiteName: "Choosers", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	ctx := context.Background()
	info := streamfield.ResolversFrom(ctx).PageInfo
	if info == nil {
		t.Fatal("no page-info resolver: a constrained page chooser could not check anything")
	}
	if streamfield.ResolversFrom(ctx).DocumentType == nil || streamfield.ResolversFrom(ctx).ImageType == nil {
		t.Error("no media-type resolver: a constrained document or image chooser could not check anything")
	}

	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	contentType, live, err := info(ctx, home.ID)
	if err != nil || contentType != home.ContentType || live != home.Live {
		t.Errorf("page info = %q/%v (%v), want %q/%v", contentType, live, err, home.ContentType, home.Live)
	}

	create := func(p page.PageInterface, publish bool) *page.BasePage {
		t.Helper()
		if err := store.CreatePage(ctx, home, p); err != nil {
			t.Fatal(err)
		}
		if publish {
			if err := store.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.GetPage(ctx, p.GetBasePage().ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	accepted := &webTestPage{}
	accepted.Title, accepted.Slug = "Accepted", "accepted"
	livePage := create(accepted, true)

	draft := &webTestPage{}
	draft.Title, draft.Slug = "Draft", "draft"
	draftPage := create(draft, false)

	other := &apiOnlyPage{}
	other.Title, other.Slug = "Other", "other"
	otherPage := create(other, true)

	if _, ok := streamfield.LookupBlock("page_chooser.webtest"); !ok {
		blocks.RegisterPageChooser("page_chooser.webtest", &webTestPage{})
	}

	render := func(id uint) (string, error) {
		t.Helper()
		b, ok := streamfield.LookupBlock("page_chooser.webtest")
		if !ok {
			t.Fatal("page_chooser.webtest is not registered")
		}
		if err := json.Unmarshal(streamfield.ObjectPayload(b, []byte(strconv.FormatUint(uint64(id), 10))), b); err != nil {
			t.Fatal(err)
		}
		out, err := streamfield.Render(ctx, b)
		return string(out), err
	}

	out, err := render(livePage.ID)
	if err != nil || !strings.Contains(out, "href=") || !strings.Contains(out, "accepted") {
		t.Errorf("an accepted live page rendered %q, %v", out, err)
	}

	if out, err := render(draftPage.ID); err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	if out, err := render(otherPage.ID); err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	// A broken reference is reported, not hidden.
	if _, err := render(9999); err == nil {
		t.Error("a missing page should be reported")
	}

	img := &media.Image{Title: "Holiday", File: "holiday.png", MimeType: "image/png"}
	if err := app.DB().Create(img).Error; err != nil {
		t.Fatal(err)
	}
	if got := media.DocumentRef(img.ID).HTML(); got != "" {
		t.Errorf("a missing document shows the image with its id: %s", got)
	}
	if typ, err := streamfield.ResolversFrom(ctx).DocumentType(ctx, img.ID); err == nil {
		t.Errorf("a missing document has the type of the image with its id: %s", typ)
	}

	book, ok := streamfield.LookupBlock("document_chooser.book")
	if !ok {
		book = blocks.RegisterDocumentChooser("document_chooser.book", "epub", "jpg", "tif")
	}
	for name, shown := range map[string]bool{"tales.EPUB": true, "scan.tiff": true, "torn.jpeg": true, "notes.txt": false} {
		doc, err := app.Media().UploadDocument(ctx, media.Document{Title: name, DownloadFilename: name}, strings.NewReader("the content"))
		if err != nil {
			t.Fatal(err)
		}
		chosen, err := streamfield.Decode(book, []byte(strconv.FormatUint(uint64(doc.ID), 10)))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := streamfield.Render(ctx, chosen); err != nil || (out != "") != shown {
			t.Errorf("%s in a chooser for books: %q, %v", name, out, err)
		}
	}
}

func TestPublicSiteErrorPages(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("templates/404.html", `<title>{{.Title}}</title><p>Nowhere: {{.Path}}</p>`)

	t.Chdir(dir)

	newApp := func(cfg gotail.Config) (*gotail.App, http.Handler) {
		t.Helper()
		cfg.DB = testutil.NewMemoryDB(t)
		if cfg.MediaDir == "" {
			cfg.MediaDir = t.TempDir()
		}
		app, err := gotail.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Close() })
		app.Setup()
		return app, app.Handler()
	}

	get := func(engine http.Handler, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	_, engine := newApp(gotail.Config{SecretKey: testutil.SecretKey, SiteName: "Error Test"})
	w := get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	if body := w.Body.String(); !strings.Contains(body, "<title>404 Not Found</title>") || !strings.Contains(body, "Nowhere: /nowhere") {
		t.Errorf("404 body = %s", body)
	}

	// Without a template of its own the project gets the shipped page.
	t.Chdir(t.TempDir())
	_, engine = newApp(gotail.Config{SecretKey: testutil.SecretKey})
	w = get(engine, "/nowhere")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "This page could not be found") {
		t.Errorf("shipped 404 = %s", body)
	}
}

type retiredPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (retiredPage) ContentType() string { return "e2e.RetiredPage" }

func (retiredPage) AllowedParentTypes() []string { return nil }

func (retiredPage) AllowedChildTypes() []string { return nil }

func (retiredPage) TemplatePath() string { return e2eTemplatePath }

func TestPagesOfATypeThatIsGone(t *testing.T) {
	env := newEnv(t, &retiredPage{})
	for _, slug := range []string{"news", "more"} {
		id := env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.RetiredPage","title":"News","slug":"`+slug+`"}`)["id"]
		env.must(t, "PUT", fmt.Sprint("pages/", id), `{"title":"News","slug":"`+slug+`","body":"x"}`)
		env.must(t, "POST", fmt.Sprintf("pages/%v/publish", id), "")
	}
	page.ResetPageTypes()
	page.RegisterPageType(&page.RootPage{})
	page.RegisterPageType(&e2ePage{})
	if w := visit(env.app, "/news"); w.Code != http.StatusNotFound {
		t.Errorf("a visitor gets %d, want 404", w.Code)
	}
	env.must(t, "GET", "pages/3", "")
	if w, out := env.do(t, "POST", "/admin/api/pages/3/publish", ""); w.Code != 400 || out["error"] == nil {
		t.Errorf("publishing it: %d %v", w.Code, out)
	}
	if w, out := env.do(t, "PUT", "/admin/api/pages/3", `{"title":"News","slug":"news"}`); w.Code != 400 || out["error"] == nil {
		t.Errorf("saving it: %d %v", w.Code, out)
	}
	version := env.must(t, "GET", "pages/3/revisions", "")["rows"].([]any)[0].(map[string]any)["id"]
	env.must(t, "GET", "pages/3/revisions/diff?from=published&to=current", "")
	env.must(t, "GET", fmt.Sprintf("pages/3/revisions/diff?from=current&to=%v", version), "")
	if w, out := env.do(t, "POST", fmt.Sprintf("/admin/api/pages/3/revisions/%v/restore", version), ""); w.Code != 400 || out["error"] == nil {
		t.Errorf("restoring it: %d %v", w.Code, out)
	}
	env.must(t, "POST", "pages/4/unpublish", "")
	if out := env.must(t, "POST", "pages/bulk", `{"action":"move","ids":[4],"parent":3}`); fmt.Sprint(out["results"].([]any)[0].(map[string]any)["ok"]) != "true" {
		t.Errorf("moving it: %v", out)
	}
	env.must(t, "DELETE", "pages/3", "")
}

func TestADraftDoesNotTouchTheSitemap(t *testing.T) {
	env := newEnv(t)
	lastmod := func() string {
		return regexp.MustCompile(`<lastmod>.*?</lastmod>`).FindString(visit(env.app, "/sitemap.xml").Body.String())
	}
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"First"}`)
	env.must(t, "POST", "pages/2/publish", "")
	before := lastmod()
	time.Sleep(1100 * time.Millisecond)
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"Only a draft"}`)
	if after := lastmod(); before == "" || after != before {
		t.Errorf("a draft moved the date in the sitemap from %s to %s", before, after)
	}
}

func TestTheHistoryKeepsAnUnpublishing(t *testing.T) {
	env := newEnv(t)
	env.must(t, "PUT", "pages/2", `{"title":"Home","slug":"home","body":"First"}`)
	for _, step := range []string{"publish", "unpublish", "publish"} {
		env.must(t, "POST", "pages/2/"+step, "")
	}
	var history []string
	for _, r := range env.must(t, "GET", "pages/2/revisions", "")["rows"].([]any) {
		history = append(history, fmt.Sprint(r.(map[string]any)["status"]))
	}
	if !slices.Equal(history, []string{"published", "unpublished", "published"}) {
		t.Errorf("the history says %v", history)
	}
}

// A site without drafts publishes each save in a handler of AfterSave, and another one in the evening what the day has brought.
func TestTheHistoryKnowsWhatCodeHasPublished(t *testing.T) {
	env := newEnv(t)
	defer hooks.Reset()
	ctx, app := context.Background(), env.app
	save := func(body string) {
		env.must(t, "PUT", "pages/2", fmt.Sprintf(`{"title":"Home","slug":"home","body":%q}`, body))
	}
	publish := func(store *page.Store) error {
		p, err := store.GetDraft(ctx, 2)
		if err != nil {
			return err
		}
		return store.Publish(ctx, p)
	}
	check := func(when string, want ...string) {
		t.Helper()
		out := env.must(t, "GET", "pages/2/revisions", "")
		var got []string
		for _, r := range out["rows"].([]any) {
			status := fmt.Sprint(r.(map[string]any)["status"])
			if r.(map[string]any)["id"] == out["published_id"] {
				status = "online"
			}
			got = append(got, status)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the history says %v, want %v", when, got, want)
		}
	}

	save("One")
	if err := publish(app.Pages()); err != nil {
		t.Fatal(err)
	}
	check("published by a job", "online")
	save("Two")
	if err := app.DB().Transaction(func(tx *gorm.DB) error { return publish(page.NewStore(tx)) }); err != nil {
		t.Fatal(err)
	}
	check("published in a transaction of the project", "online", "published")
	env.must(t, "POST", "pages/2/unpublish", "")
	if err := publish(app.Pages()); err != nil {
		t.Fatal(err)
	}
	check("published again", "online", "unpublished", "published", "published")
	hooks.AfterSave(func(ctx context.Context, p *e2ePage) error { return app.Pages().Publish(ctx, p) })
	save("Three")
	check("published by a handler", "online", "published", "unpublished", "published", "published")

	p, err := app.Pages().GetDraft(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	p.(*e2ePage).Body = "By code"
	if err := app.Pages().Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	check("published with a text that nobody has saved", "online", "published", "unpublished", "published", "published")
}

func TestALinkFollowsItsPage(t *testing.T) {
	env := newStories(t, `{{.Text.HTML}}`)
	add := func(slug, text string) string {
		t.Helper()
		id := env.must(t, "POST", "pages", fmt.Sprintf(`{"parent":"2","content_type":"e2e.StoryPage","title":%q,"slug":%q}`, slug, slug))["id"]
		env.must(t, "PUT", fmt.Sprint("pages/", id), fmt.Sprintf(`{"title":%q,"slug":%q,"text":%q}`, slug, slug, text))
		env.must(t, "POST", fmt.Sprintf("pages/%v/publish", id), "")
		return fmt.Sprint(id)
	}
	times := add("times", "<p>Every hour</p>")
	add("home-story", fmt.Sprintf(`<p>See the <a href="page:%s#winter">times</a>.</p>`, times))
	shows := func(want string) {
		t.Helper()
		if got := strings.TrimSpace(visit(env.app, "/home-story").Body.String()); got != want {
			t.Errorf("the page shows %s, want %s", got, want)
		}
	}
	shows(`<p>See the <a href="/times#winter">times</a>.</p>`)
	env.must(t, "PUT", "pages/"+times, `{"title":"Timetable","slug":"timetable","text":"<p>Every hour</p>"}`)
	env.must(t, "POST", "pages/"+times+"/publish", "")
	shows(`<p>See the <a href="/timetable#winter">times</a>.</p>`)
	env.must(t, "POST", "pages/"+times+"/unpublish", "")
	shows(`<p>See the times.</p>`)
	env.must(t, "POST", "pages/"+times+"/publish", "")
	shows(`<p>See the <a href="/timetable#winter">times</a>.</p>`)
	env.must(t, "DELETE", "pages/"+times, "")
	shows(`<p>See the times.</p>`)

	if found := fmt.Sprint(env.must(t, "GET", "search?q=page", "")["results"]); strings.Contains(found, "home-story") {
		t.Errorf("the search finds a reference: %s", found)
	}
}

type loud struct{ richtext.TiptapBackend }

func (l loud) HTML(ctx context.Context, stored string) (template.HTML, error) {
	out, err := l.TiptapBackend.HTML(ctx, stored)
	return template.HTML(strings.ReplaceAll(string(out), "<p>", `<p class="loud">`)), err
}

func (loud) Editor() (script, style []byte) {
	return []byte("gotailAdmin.registerRichTextEditor({ render: function () {} });"), []byte(".loud {}")
}

func TestAProjectBringsItsOwnRichText(t *testing.T) {
	needsTheAdmin(t)
	app := adminApp(t, gotail.Config{RichText: loud{}})
	t.Cleanup(func() { richtext.UseDefaultBackend(nil) })
	if got := richtext.RichText("<p>Hi</p><script>x</script>").HTML(); got != `<p class="loud">Hi</p>` {
		t.Errorf("shown as %s", got)
	}
	admin := serveAdmin(app, "/admin/").Body.String()
	for _, name := range []string{"rich-text.js", "rich-text.css"} {
		if !strings.Contains(admin, name) {
			t.Errorf("the admin does not load %s", name)
		}
	}
}

// asIs is an editor that knows no references such as "image:1".
type asIs struct{}

func (asIs) HTML(_ context.Context, stored string) (template.HTML, error) {
	return template.HTML(stored), nil
}

func (asIs) Editor() (script, style []byte) { return nil, nil }

func TestACopiedPictureIsShownInEveryEditor(t *testing.T) {
	env := newStories(t, `{{.Text.HTML}}`)
	t.Cleanup(func() { richtext.UseDefaultBackend(nil) })
	if err := env.app.DB().Create(&media.Image{Title: "Crane", File: "images/original/crane.png", AltText: "A crane"}).Error; err != nil {
		t.Fatal(err)
	}
	env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.StoryPage","title":"Story","slug":"story"}`)
	const copied, shown = `<img src="http://example.com/media/images/original/crane.png">`, `<img src="/media/images/original/crane.png" alt="A crane">`
	// In this order, because a text that is saved as it is stored stays like that.
	for _, c := range []struct {
		editor richtext.Backend
		want   string
	}{{nil, shown}, {asIs{}, copied}} {
		richtext.UseDefaultBackend(c.editor)
		env.must(t, "PUT", "pages/3", fmt.Sprintf(`{"title":"Story","slug":"story","text":%q}`, copied))
		env.must(t, "POST", "pages/3/publish", "")
		if got := visit(env.app, "/story").Body.String(); got != c.want {
			t.Errorf("with %T the page shows %s, want %s", c.editor, got, c.want)
		}
	}
}

type story struct {
	page.BasePage `gorm:"embedded"`
	Summary       string `json:"summary"`
}

func (story) ContentType() string          { return "news.Story" }
func (story) TemplatePath() string         { return "" }
func (story) AllowedParentTypes() []string { return nil }
func (story) AllowedChildTypes() []string  { return nil }

type plainPage struct {
	page.BasePage `gorm:"embedded"`
}

func (plainPage) ContentType() string          { return "news.Plain" }
func (plainPage) TemplatePath() string         { return "" }
func (plainPage) AllowedParentTypes() []string { return nil }
func (plainPage) AllowedChildTypes() []string  { return nil }

func TestPlainGormReadsPageTypes(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &plainPage{}, &story{}) // the home page is a plain one
	ctx, pages := context.Background(), page.NewStore(db)
	root, err := pages.GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b", "a", "c"} {
		s := &story{Summary: "about " + name}
		s.Title, s.Slug = name, name
		if err := pages.CreatePage(ctx, root, s); err != nil {
			t.Fatal(err)
		}
	}
	other := &plainPage{}
	other.Title, other.Slug = "plain", "plain"
	if err := pages.CreatePage(ctx, root, other); err != nil {
		t.Fatal(err)
	}

	var stories []story
	if err := db.Where("title <> ?", "c").Order("summary DESC").Find(&stories).Error; err != nil {
		t.Fatal(err)
	}
	if len(stories) != 2 || stories[0].Title != "b" || stories[0].Summary != "about b" {
		t.Errorf("Find gives %+v", stories)
	}
	var first, taken story
	if err := db.First(&first, "summary = ?", "about c").Error; err != nil || first.Title != "c" {
		t.Errorf("First gives %q, %v", first.Title, err)
	}
	if err := db.Where(&story{Summary: "about a"}).Take(&taken, "title = ?", "a").Error; err != nil || taken.Summary != "about a" {
		t.Errorf("Take gives %q, %v", taken.Summary, err)
	}
	var b story
	notes := db.Table("gotail_pages AS other").Where("other.id = gotail_pages.id AND other.title = ?", "b")
	if err := db.Joins("JOIN gotail_pages above ON above.id < gotail_pages.id").Where("EXISTS (?)", notes.Select("1")).Order("gotail_pages.title").First(&b).Error; err != nil || b.Summary != "about b" {
		t.Errorf("a query with the name of the table gives %q, %v", b.Summary, err)
	}
	var names []string
	if err := db.Model(&story{}).Order("summary").Pluck("summary", &names).Error; err != nil || strings.Join(names, ",") != "about a,about b,about c" {
		t.Errorf("Pluck gives %v, %v", names, err)
	}
	rows, err := db.Model(&story{}).Select("summary").Rows()
	if err != nil {
		t.Fatal(err)
	}
	rows.Close()

	var n int64
	if err := db.Model(&plainPage{}).Where("title = ?", "a").Or("title <> ?", "a").Count(&n).Error; err != nil || n != 2 {
		t.Errorf("%d plain pages, %v; want 2", n, err)
	}
	if err := db.Model(&page.BasePage{}).Where("depth > 0").Count(&n).Error; err != nil || n != 5 {
		t.Errorf("%d pages of any type, %v; want 5", n, err)
	}
	for _, p := range []page.PageInterface{other, &b} {
		if err := pages.DeletePage(ctx, p.GetBasePage(), true); err != nil {
			t.Fatal(err)
		}
		if err := db.Unscoped().Model(p).Where("title = ?", p.GetBasePage().Title).Count(&n).Error; err != nil || n != 0 {
			t.Errorf("%d deleted pages %s, %v; want none", n, p.GetBasePage().Title, err)
		}
	}
}

type remark struct {
	ID      uint
	Text    string
	StoryID uint
	Story   story
}

func TestPlainGormChangesNoPages(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &plainPage{}, &story{})
	ctx, pages := context.Background(), page.NewStore(db)
	root, err := pages.GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	s := &story{Summary: "short"}
	s.Title, s.Slug = "Fog", "fog"
	if err := pages.CreatePage(ctx, root, s); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&remark{}); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		var rows []map[string]any
		if err := db.Table("gotail_pages").Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(rows)
	}
	before := stored()
	for name, change := range map[string]*gorm.DB{
		"Delete":             db.Where("live = ?", false).Delete(&story{}),
		"Unscoped Delete":    db.Unscoped().Delete(s),
		"Update":             db.Model(&story{}).Where("live = ?", false).Update("no_index", true),
		"Updates":            db.Model(s).Updates(map[string]any{"title": "Mist"}),
		"Save":               db.Save(s),
		"Create":             db.Create(&story{Summary: "new"}),
		"Create of others":   db.Create(&[]plainPage{{}, {}}),
		"a new page in rows": db.Create(&remark{Story: story{Summary: "new"}}),
		"all that rows have": db.Session(&gorm.Session{FullSaveAssociations: true}).Create(&remark{Story: *s}),
	} {
		if change.Error == nil || !strings.Contains(change.Error.Error(), "app.Pages()") {
			t.Errorf("%s: the error is %v", name, change.Error)
		}
	}
	if after := stored(); after != before {
		t.Errorf("the pages were\n%s\nand are\n%s", before, after)
	}

	note := remark{Text: "Nice", Story: *s}
	if err := db.Create(&note).Error; err != nil || note.StoryID != s.ID {
		t.Fatalf("a row that points to a page is not saved: %d, %v", note.StoryID, err)
	}
	var read remark
	if err := db.Preload("Story").First(&read).Error; err != nil || read.Story.Summary != "short" {
		t.Errorf("Preload gives %q, %v", read.Story.Summary, err)
	}
	read.Text = "Very nice"
	if err := db.Save(&read).Error; err != nil {
		t.Errorf("a row that has loaded its page is not saved: %v", err)
	}
	if err := db.Joins("Story").First(&read).Error; err == nil || !strings.Contains(err.Error(), `Preload("Story")`) {
		t.Errorf("Joins, which would read empty fields, gives the error %v", err)
	}
	if err := db.Joins("Story", db.Select("title")).First(&read, `"Story"."slug" = ?`, "fog").Error; err != nil || read.Story.Title != "Fog" {
		t.Errorf("Joins with one shared field gives %q, %v", read.Story.Title, err)
	}
}

func TestAPageCannotHideBehindGoTail(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	ctx, store := context.Background(), project.Pages()
	below := func(parent *page.BasePage, slug string) error {
		p := &section{}
		p.Title, p.Slug = slug, slug
		return store.CreatePage(ctx, parent, p)
	}
	for _, slug := range []string{"admin", "media", "static"} {
		if err := below(project.home, slug); !errors.Is(err, page.ErrSlugTaken) {
			t.Errorf("a page at /%s: %v", slug, err)
		}
	}
	news := project.publish(project.home, "news", &section{})
	if err := below(news, "media"); err != nil {
		t.Errorf("a page at /news/media: %v", err)
	}
	for what, save := range map[string]func() error{
		"a new site": func() error {
			return store.CreateSite(ctx, &page.Site{Hostname: "news.example.com", RootPageID: news.ID})
		},
		"the default site": func() error {
			site, err := store.FindDefaultSite(ctx)
			if err != nil {
				return err
			}
			site.RootPageID = news.ID
			return store.UpdateSite(ctx, *site)
		},
	} {
		if err := save(); err == nil || !strings.Contains(err.Error(), "The page media would be at /media") {
			t.Errorf("%s starts at /news: %v", what, err)
		}
	}
	if code, body := project.visit("/news/media"); code != 404 {
		t.Errorf("a draft answers %d %q", code, body)
	}
}

type Plain struct {
	page.BasePage `gorm:"embedded"`
}

func (Plain) ContentType() string          { return "test.Plain" }
func (Plain) TemplatePath() string         { return "" }
func (Plain) AllowedParentTypes() []string { return nil }
func (Plain) AllowedChildTypes() []string  { return nil }

type inPanelsOfSnippets struct{ Plain }

func (inPanelsOfSnippets) EditFields() []snippet.FieldGroup { return nil }

type withManyNames struct{ Plain }

func (withManyNames) DisplayName() []string { return nil }

type forStories struct{ blocks.CharBlock }

func (forStories) GetContext(*gotail.Request) ([]string, error) { return nil, nil }

type forReaders struct{ blocks.CharBlock }

func (*forReaders) GetContext() string { return "" }

type forNobody struct{ blocks.CharBlock }

func (forNobody) RenderPublic() string { return "" }

// Go takes a method with another form for something else, and GoTail would never call it.
func TestAMethodWithAWrongFormStopsTheStart(t *testing.T) {
	page.ResetPageTypes()
	defer page.ResetPageTypes()
	defer streamfield.ResetBlocks()
	for want, register := range map[string]func(){
		"EditFields has to be func() []page.FieldGroup":                                                   func() { page.RegisterPageType(&inPanelsOfSnippets{}) },
		"DisplayName has to be func() string":                                                             func() { page.RegisterPageType(&withManyNames{}) },
		"*tests.forStories: the method GetContext has to be func(*gotail.Request) (interface {}, error)":  func() { streamfield.RegisterBlock(&forStories{}) },
		"tests.forReaders: the method GetContext has to be func(*gotail.Request) (interface {}, error)":   func() { streamfield.RegisterBlock(forReaders{}) },
		"tests.forNobody: the method RenderPublic has to be func(context.Context) (template.HTML, error)": func() { streamfield.RegisterBlock(forNobody{}) },
	} {
		func() {
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, want) {
					t.Errorf("it says %q, and not that %s", said, want)
				}
			}()
			register()
		}()
	}
}

func TestSnippetsAndSettingsCanBeRegisteredByValue(t *testing.T) {
	defer snippet.ResetSnippets()
	defer setting.ResetSettings()
	snippet.RegisterSnippet(author{})
	setting.RegisterSetting(footerSetting{})
	newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{})
}

func TestTheStartNamesAnEntryTypeThatIsNotRegistered(t *testing.T) {
	snippet.ResetSnippets()
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	newProject(t, gotail.Config{}, map[string]string{"optional.html": ``}, &optional{})
	if !strings.Contains(log.String(), "field=tests.optional.Author type=snippet.Ref[") {
		t.Errorf("the log says\n%s", &log)
	}
}
