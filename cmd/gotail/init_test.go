package main

import (
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scaffoldPageData stands in for a page: the fields and the one method the
// scaffolded document reaches for.
type scaffoldPageData struct {
	Title           string
	MetaTitle       string
	MetaDescription string
	OGTitle         string
	OGDescription   string
	CanonicalURL    string
	NoIndex         bool
}

func (p scaffoldPageData) GetAbsoluteURL() string { return "http://localhost:8080/" }

func (p scaffoldPageData) GetURL() string { return "/" }

// TestParseInitArgs: the name and the site's name come from the arguments, and
// anything else is refused rather than ignored.
func TestParseInitArgs(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		name     string
		siteName string
		wantErr  bool
	}{
		{args: []string{"mysite"}, name: "mysite"},
		{args: []string{"mysite", "--site-name", "Acme"}, name: "mysite", siteName: "Acme"},
		{args: []string{"mysite", "--site-name=Acme"}, name: "mysite", siteName: "Acme"},
		{args: []string{"--site-name", "Acme", "mysite"}, name: "mysite", siteName: "Acme"},
		{args: []string{"mysite", "--site-name", "  Acme  "}, name: "mysite", siteName: "Acme"},
		{args: []string{"mysite", "--site-name"}, wantErr: true},
		{args: []string{"--nope", "mysite"}, wantErr: true},
		{args: []string{"a", "b"}, wantErr: true},
		{args: nil, wantErr: true},
	} {
		name, siteName, err := parseInitArgs(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%v: expected an error", tc.args)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v: %v", tc.args, err)
			continue
		}
		if name != tc.name || siteName != tc.siteName {
			t.Errorf("%v: name=%q siteName=%q, want %q %q", tc.args, name, siteName, tc.name, tc.siteName)
		}
	}
}

// TestPromptSiteName: the question offers the project's name, and takes it when
// nothing else is typed.
func TestPromptSiteName(t *testing.T) {
	for _, tc := range []struct{ typed, want string }{
		{"Acme\n", "Acme"},
		{"  Acme  \n", "Acme"},
		{"\n", "mysite"},
		{"", "mysite"},
	} {
		var out strings.Builder
		got, err := promptSiteName(strings.NewReader(tc.typed), &out, "mysite")
		if err != nil {
			t.Fatalf("typed %q: %v", tc.typed, err)
		}
		if got != tc.want {
			t.Errorf("typed %q: got %q, want %q", tc.typed, got, tc.want)
		}
		if !strings.Contains(out.String(), "[mysite]") {
			t.Errorf("the question does not offer the fallback: %q", out.String())
		}
	}
}

// TestInitUsesTheSiteName: the scaffolded main.go and template carry the name
// given, so the two agree on what the site is called.
func TestInitUsesTheSiteName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir, "--site-name", "Acme"}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), `SiteName:    "Acme"`) {
		t.Errorf("main.go does not carry the site's name:\n%s", main)
	}
	page, err := os.ReadFile(filepath.Join(dir, "templates", "home_page.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `>Acme</a>`) {
		t.Errorf("the top bar does not carry the site's name:\n%s", page)
	}
	// A name with a quote or an angle bracket must not break either file.
	dir2 := filepath.Join(t.TempDir(), "other")
	if err := runInit([]string{dir2, "--site-name", `He said "hi" <b>`}); err != nil {
		t.Fatalf("runInit with punctuation: %v", err)
	}
	main2, err := os.ReadFile(filepath.Join(dir2, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main2), `SiteName:    "He said \"hi\" <b>"`) {
		t.Errorf("a name with quotes is not escaped for Go:\n%s", main2)
	}
}

// TestScaffoldedFilesCarryNoPlaceholder: the placeholder is scaffolding, not
// output. A file that still has it is a bug the project would ship.
func TestScaffoldedFilesCarryNoPlaceholder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir, "--site-name", "Acme"}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), siteNamePlaceholder) {
			t.Errorf("%s still contains %s", path, siteNamePlaceholder)
		}
		return nil
	})
}

// TestScaffoldedTemplatesCompose: the page extends the layout by name, which
// only works when both are in one set — the same set the site builds. The
// rendered result is covered in site; this is that the scaffold's own two
// strings fit together.
func TestScaffoldedTemplatesCompose(t *testing.T) {
	set := template.New("…layouts…")
	if _, err := set.New("base.html").Parse(baseTemplateHTML); err != nil {
		t.Fatalf("the scaffolded layout does not parse: %v", err)
	}
	pageSet, err := set.Clone()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pageSet.New("home_page.html").Parse(homePageHTML); err != nil {
		t.Fatalf("the scaffolded page template does not parse: %v", err)
	}

	// Render it as the site would, so the landing screen is checked as a document
	// and not merely as text.
	var sb strings.Builder
	data := scaffoldPageData{Title: "My Site"}
	if err := pageSet.ExecuteTemplate(&sb, "home_page.html", data); err != nil {
		t.Fatalf("rendering the scaffolded home page: %v", err)
	}
	rendered := sb.String()
	if os.Getenv("GOTAIL_SHOW_SCAFFOLD") != "" {
		t.Logf("rendered:\n%s", rendered)
	}
	for _, want := range []string{
		"<title>My Site</title>",
		"Welcome to your new GoTail project!",
		// The placeholder is what the repository holds; the file written to disk
		// has the name in its place, which TestInitUsesTheSiteName checks.
		`<a class="topbar__brand" href="/">` + siteNamePlaceholder + `</a>`,
		`class="topbar__github" href="https://github.com/gotailhq/gotail"`, // the mark in the other corner
		`<img class="landing__mark" src="/static/gotail-mark.svg"`,         // the GoTail mark above the title
		`<span class="landing__here">My Site</span>`,                       // the page, named not linked
		`<a href="https://github.com/gotailhq/gotail#readme">documentation</a>`,
		`<a href="/admin/">/admin/</a>`, // where to go next, in its own line of text
		`href="/static/style.css"`,
		"<!doctype html>",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("the rendered home page is missing %q:\n%s", want, rendered)
		}
	}
	// Nothing may be left unrendered, and the page carries no build-time notes:
	// a comment explaining the scaffold does not belong on the page itself.
	if strings.Contains(rendered, "{{") {
		t.Errorf("an action was left unrendered:\n%s", rendered)
	}
	if strings.Contains(rendered, "<!--") {
		t.Errorf("the scaffolded page carries a comment a visitor can read:\n%s", rendered)
	}

	// What a project gets: the SEO head, the landing screen, and the stylesheet.
	for _, want := range []string{
		`{{block "title" .}}`,
		`{{block "body" .}}`,
		`{{.MetaTitle}}`,
		`{{.MetaDescription}}`,
		`{{.CanonicalURL}}`,
		`{{if .NoIndex}}`,
		`{{.OGTitle}}`,
		`{{.OGDescription}}`,
		`{{.GetAbsoluteURL}}`,
		`rel="canonical"`,
		`content="noindex, follow"`,
		`property="og:`,
		`href="/static/style.css"`,
	} {
		if !strings.Contains(baseTemplateHTML, want) {
			t.Errorf("the scaffolded document does not use %s", want)
		}
	}
	// The document carries no chrome of its own: a header, a nav or a footer is
	// something a project adds, not something it has to delete.
	for _, unwanted := range []string{"<header", "<nav", "<footer", "site-main"} {
		if strings.Contains(baseTemplateHTML, unwanted) {
			t.Errorf("the scaffolded document carries %s, which a project should add itself", unwanted)
		}
	}
	if !strings.Contains(homePageHTML, `{{template "base.html" .}}`) {
		t.Error(`the page template does not invoke "base.html"`)
	}
	// And the first page is a landing screen pointing at the admin, showing a
	// field of the page it was given.
	for _, want := range []string{
		`{{define "body"}}`,
		`href="/admin/"`,
		"landing__title",
		`{{.Title}}`,
	} {
		if !strings.Contains(homePageHTML, want) {
			t.Errorf("the scaffolded home page does not use %s", want)
		}
	}
	// The scaffolded page type carries no fields of its own: BasePage is the title,
	// the slug, the URL and the SEO fields.
	if strings.Contains(pageTemplate("mysite"), "Body") {
		t.Error("the scaffolded page type should have no fields beyond BasePage")
	}

	// Methods that take an argument cannot be called from a template, so the head
	// writes the fallbacks out instead of asking Go for them.
	for _, bad := range []string{"EffectiveMetaTitle", "EffectiveMetaDescription"} {
		if strings.Contains(baseTemplateHTML, bad) {
			t.Errorf("a template cannot call %s: it takes arguments", bad)
		}
	}
}

// TestInitWritesTheSite: the scaffold produces the layout, the page template it
// points at, and the stylesheet the layout links.
func TestInitWritesTheSite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	for _, want := range []string{
		filepath.Join(dir, "templates", "base.html"),
		filepath.Join(dir, "templates", "home_page.html"),
		filepath.Join(dir, "static", "style.css"),
		filepath.Join(dir, "static", "gotail-mark.svg"),
		filepath.Join(dir, "static", "github-mark.svg"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("the scaffold did not write %s: %v", want, err)
		}
	}
	// The mark is an SVG the page points at, not something the page inlines.
	mark, err := os.ReadFile(filepath.Join(dir, "static", "gotail-mark.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(mark), "<svg") {
		t.Error("the scaffolded mark is not an SVG")
	}
	// The template the scaffolded page type names has to be the file written.
	if !strings.Contains(pageTemplate("mysite"), `"templates/home_page.html"`) {
		t.Error("the scaffolded page type points at a template the scaffold does not write")
	}
	// The stylesheet is served at /static/* and is not a template.
	if !strings.Contains(siteCSS, "--measure") {
		t.Error("the scaffolded stylesheet is empty or not the one written")
	}
	if strings.Contains(siteCSS, "{{") {
		t.Error("the stylesheet is static: it must not contain template actions")
	}
}
