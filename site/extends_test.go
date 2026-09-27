package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// A layout, a partial it pulls in, and two pages that extend the layout. Each
// level re-declares the block it changes, which both overrides its parent and
// hands a slot to whatever extends it.
const extLayout = `<!doctype html>
<html><head><title>{{block "title" .}}My Site{{end}}</title>
{{template "meta.html" .}}</head>
<body>
<header>{{block "header" .}}site header{{end}}</header>
<main>{{block "content" .}}{{end}}</main>
<footer>{{block "footer" .}}site footer{{end}}</footer>
</body></html>`

const extMeta = `<meta name="generator" content="GoTail">`

const extHomeHTML = `{{define "title"}}Home — My Site{{end}}
{{define "content"}}<h1>{{.Title}}</h1><p>{{.Body}}</p>{{end}}
{{template "layout.html" .}}`

const extArticleHTML = `{{define "title"}}{{.Title}} — Blog{{end}}
{{define "content"}}<article><h2>{{.Title}}</h2><p>{{.Body}}</p></article>{{end}}
{{template "layout.html" .}}`

// A middle layer: it extends the layout and is itself extended by a page.
const extSectionHTML = `{{define "header"}}<nav>Blog</nav>{{end}}
{{define "content"}}<h1>{{.Title}}</h1>{{.Body}}{{end}}
{{template "layout.html" .}}`

const extSectionPageHTML = `{{define "title"}}{{.Title}} — Blog{{end}}
{{define "content"}}<article><h2>{{.Title}}</h2>{{.Body}}</article>{{end}}
{{template "section.html" .}}`

// A page that extends the layout directly must not inherit the section's blocks.
const extPlainHTML = `{{define "title"}}{{.Title}}{{end}}
{{template "layout.html" .}}`

type extPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000;index"`
}

func (p extPage) ContentType() string          { return "ext.HomePage" }
func (p extPage) AllowedParentTypes() []string { return nil }
func (p extPage) AllowedChildTypes() []string  { return nil }
func (p extPage) TemplatePath() string         { return filepath.Join(extDir, "home_page.html") }

type extArticlePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000;index"`
}

func (p extArticlePage) ContentType() string          { return "ext.ArticlePage" }
func (p extArticlePage) AllowedParentTypes() []string { return nil }
func (p extArticlePage) AllowedChildTypes() []string  { return nil }
func (p extArticlePage) TemplatePath() string {
	return filepath.Join(extDir, "article_page.html")
}

type extSectionPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000;index"`
}

func (p extSectionPage) ContentType() string          { return "ext.SectionPage" }
func (p extSectionPage) AllowedParentTypes() []string { return nil }
func (p extSectionPage) AllowedChildTypes() []string  { return nil }
func (p extSectionPage) TemplatePath() string {
	return filepath.Join(extDir, "section_page.html")
}

type extPlainPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000;index"`
}

func (p extPlainPage) ContentType() string          { return "ext.PlainPage" }
func (p extPlainPage) AllowedParentTypes() []string { return nil }
func (p extPlainPage) AllowedChildTypes() []string  { return nil }
func (p extPlainPage) TemplatePath() string         { return filepath.Join(extDir, "plain.html") }

var extDir string

func TestTemplatesExtendEachOther(t *testing.T) {
	dir := t.TempDir()
	extDir = dir
	for name, body := range map[string]string{
		"layout.html":       extLayout,
		"meta.html":         extMeta,
		"home_page.html":    extHomeHTML,
		"article_page.html": extArticleHTML,
		"section.html":      extSectionHTML,
		"section_page.html": extSectionPageHTML,
		"plain.html":        extPlainHTML,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	page.ResetPageTypes()
	page.RegisterPageType(&extPage{})
	page.RegisterPageType(&extArticlePage{})
	page.RegisterPageType(&extSectionPage{})
	page.RegisterPageType(&extPlainPage{})

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Rendition{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(db)
	ctx := context.Background()
	root, err := pages.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home := &extPage{}
	home.BasePage.Title = "Home"
	home.BasePage.Slug = "home"
	home.Body = "welcome"
	if err := pages.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := pages.EnsureDefaultSite(ctx, "example.com", home.ID); err != nil {
		t.Fatal(err)
	}
	add := func(slug string, p page.PageInterface, body string) {
		t.Helper()
		type setter interface{ GetBasePage() *page.BasePage }
		s := p.(setter)
		s.GetBasePage().Slug = slug
		switch v := p.(type) {
		case *extArticlePage:
			v.Body = body
		case *extSectionPage:
			v.Body = body
		case *extPlainPage:
			v.Body = body
		}
		if err := pages.CreatePage(ctx, home.GetBasePage(), p); err != nil {
			t.Fatal(err)
		}
		if err := pages.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	article := &extArticlePage{}
	article.BasePage.Title = "Article"
	add("article", article, "the body")
	section := &extSectionPage{}
	section.BasePage.Title = "Section"
	add("section", section, "section body")
	plain := &extPlainPage{}
	plain.BasePage.Title = "Plain"
	add("plain", plain, "just a page")

	ms := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
	h := New(db, pages, ms, t.TempDir(), "https://example.com")
	mux := http.NewServeMux()
	h.Register(mux)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	// One level: the page fills the layout's blocks and keeps the rest.
	homeHTML := get("/")
	for _, want := range []string{
		"<title>Home — My Site</title>",
		"<header>site header</header>",
		"<h1>Home</h1><p>welcome</p>",
		"<footer>site footer</footer>",
		`content="GoTail"`, // the partial the layout pulled in by name
		"<!doctype html>",
	} {
		if !strings.Contains(homeHTML, want) {
			t.Errorf("home missing %q:\n%s", want, homeHTML)
		}
	}

	// A second page on the same layout must not see the first page's blocks.
	articleHTML := get("/article")
	for _, want := range []string{
		"<title>Article — Blog</title>",
		"<article><h2>Article</h2><p>the body</p></article>",
		"<header>site header</header>",
	} {
		if !strings.Contains(articleHTML, want) {
			t.Errorf("article missing %q:\n%s", want, articleHTML)
		}
	}
	if strings.Contains(articleHTML, "Home — My Site") {
		t.Errorf("the home page's blocks reached the article page:\n%s", articleHTML)
	}
	homeAgain := get("/")
	if !strings.Contains(homeAgain, "<title>Home — My Site</title>") ||
		!strings.Contains(homeAgain, "<h1>Home</h1><p>welcome</p>") {
		t.Errorf("the home page changed after another page loaded:\n%s", homeAgain)
	}

	// Two levels: the page extends the section, which extends the layout. The
	// page's blocks win, the section's fill the rest, the layout's defaults stand.
	sectionHTML := get("/section")
	for _, want := range []string{
		"<title>Section — Blog</title>",
		"<header><nav>Blog</nav></header>",
		"<article><h2>Section</h2>section body</article>",
		"<footer>site footer</footer>",
	} {
		if !strings.Contains(sectionHTML, want) {
			t.Errorf("section page missing %q:\n%s", want, sectionHTML)
		}
	}
	if strings.Contains(sectionHTML, "<h1>Section</h1>") {
		t.Errorf("the middle level's content was not overridden:\n%s", sectionHTML)
	}

	// A page extending the layout directly gets the layout's own defaults, not
	// the section's: a sibling is not a parent.
	plainHTML := get("/plain")
	for _, want := range []string{
		"<title>Plain</title>",
		"<header>site header</header>",
		"<footer>site footer</footer>",
		"<main></main>", // the page defines no content of its own
	} {
		if !strings.Contains(plainHTML, want) {
			t.Errorf("plain page missing %q:\n%s", want, plainHTML)
		}
	}
	if strings.Contains(plainHTML, "<nav>Blog</nav>") || strings.Contains(plainHTML, "section body") {
		t.Errorf("the section's blocks reached a page that does not extend it:\n%s", plainHTML)
	}
}

// TestExtendsName covers what a file's parent is, which reading the text cannot
// answer: a {{block}} is a slot the file renders itself, and a {{template}} inside
// one is a partial rather than a page.
func TestExtendsName(t *testing.T) {
	for _, tc := range []struct {
		what string
		body string
		want string
	}{
		{"extends at top level", `{{define "title"}}x{{end}}{{template "layout.html" .}}`, "layout.html"},
		{"a partial inside a define is not the parent", `{{define "content"}}{{template "card.html" .}}{{end}}{{template "layout.html" .}}`, "layout.html"},
		{"a partial inside a block is not the parent", `<title>{{block "title" .}}{{template "t.html" .}}{{end}}</title>{{template "layout.html" .}}`, "layout.html"},
		{"control flow does not hide the parent", `{{if .Live}}{{template "live.html" .}}{{end}}{{template "layout.html" .}}`, "layout.html"},
		{"nothing invoked", `<html><body>{{.Title}}</body></html>`, ""},
		{"only partials, no parent", `{{define "content"}}{{template "a.html" .}}{{end}}`, ""},
	} {
		if got := extendsName(tc.body); got != tc.want {
			t.Errorf("%s: extendsName = %q, want %q", tc.what, got, tc.want)
		}
	}
}

// TestTemplateExtendingItselfIsAnError: a chain that loops is reported, not
// followed until the stack runs out.
func TestTemplateExtendingItselfIsAnError(t *testing.T) {
	dir := t.TempDir()
	extDir = dir
	if err := os.WriteFile(filepath.Join(dir, "loop.html"),
		[]byte(`{{define "title"}}x{{end}}{{template "loop.html" .}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &Handler{}
	if _, err := h.pageTemplate(filepath.Join(dir, "loop.html")); err == nil {
		t.Error("a template that extends itself must be an error")
	} else {
		t.Logf("reported: %v", err)
	}
}
