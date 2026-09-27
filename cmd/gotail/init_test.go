package main

import (
	"encoding/base64"
	"go/parser"
	"go/token"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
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
	if err := runInit([]string{dir, "--site-name", "Acme"}, nil); err != nil {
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
	if err := runInit([]string{dir2, "--site-name", `He said "hi" <b>`}, nil); err != nil {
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

// TestScaffoldedFilesCarryNoPlaceholder: a placeholder is scaffolding, not
// output. Any file that still has one is a bug the project would ship.
func TestScaffoldedFilesCarryNoPlaceholder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir, "--site-name", "Acme"}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	markers := []string{namePlaceholder, modulePlaceholder, siteNameHolder, siteNameQuotedHolder, secretKeyHolder, secretKeyQuoted, frameworkHolder, replaceLineHolder}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, marker := range markers {
			if strings.Contains(string(b), marker) {
				t.Errorf("%s still contains %s", path, marker)
			}
		}
		return nil
	})
}

// scaffoldFile reads one file from the embedded template, failing the test if it
// is not there. The tests read the files that are written, so nothing can drift
// from what a project gets.
func scaffoldFile(t *testing.T, path string) string {
	t.Helper()
	b, err := scaffold.ReadFile(scaffoldRoot + "/" + path)
	if err != nil {
		t.Fatalf("reading the scaffolded %s: %v", path, err)
	}
	return string(b)
}

// TestInitIntoAPathNamesTheModuleAfterTheDirectory: `gotail init ./sites/acme`
// writes into that directory, but the module is a Go identifier, not a filesystem
// path — a project whose module name was a path would not build, and one named
// after the framework would require itself.
func TestInitIntoAPathNamesTheModuleAfterTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sites", "acme")
	if err := runInit([]string{dir}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goMod), "module acme\n") {
		t.Errorf("the module is not named after the directory:\n%s", goMod)
	}
	if strings.Contains(string(goMod), "module "+dir) {
		t.Errorf("the module name is a filesystem path:\n%s", goMod)
	}
	// The project's own package is imported through the project's name, and the
	// framework through its own: they are two different modules.
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"acme/models"`, `"` + frameworkModule + `"`} {
		if !strings.Contains(string(main), want) {
			t.Errorf("main.go does not import %s:\n%s", want, main)
		}
	}
	if strings.Contains(string(main), `"`+frameworkModule+`/models"`) {
		t.Errorf("main.go imports the project's models from the framework:\n%s", main)
	}
}

// TestInitWithoutASiteNameTakesTheDirectoryName: nobody to ask, so the project's
// own name is the answer — its last element, not the path it was created at.
func TestInitWithoutASiteNameTakesTheDirectoryName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sites", "acme")
	if err := runInit([]string{dir}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), `SiteName:    "acme"`) {
		t.Errorf("the site is not named after the directory:\n%s", main)
	}
	page, err := os.ReadFile(filepath.Join(dir, "templates", "home_page.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `>acme</a>`) {
		t.Errorf("the top bar does not carry the name:\n%s", page)
	}
}

// TestModuleName: the module is named after the last element of the directory,
// whatever form the directory arrives in.
func TestModuleName(t *testing.T) {
	for _, tc := range []struct{ dir, want string }{
		{"acme", "acme"},
		{"./acme", "acme"},
		{"sites/acme", "acme"},
		{`sites\acme`, "acme"},
		{`C:\sites\acme`, "acme"},
		{"/home/me/acme", "acme"},
		{"acme/", "acme"},
	} {
		got, err := moduleName(tc.dir)
		if err != nil {
			t.Errorf("moduleName(%q): %v", tc.dir, err)
			continue
		}
		if got != tc.want {
			t.Errorf("moduleName(%q) = %q, want %q", tc.dir, got, tc.want)
		}
	}
}

// TestModuleNameForTheCurrentDirectory: `.` names the directory it is run in,
// not a directory called "." — a module named "." is one Go refuses to read, so
// writing it into a go.mod would hand over a project that cannot build.
func TestModuleNameForTheCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	acme := filepath.Join(dir, "acme")
	if err := os.Mkdir(acme, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(acme)

	for _, arg := range []string{".", "./", filepath.Join(dir, "..", filepath.Base(dir), "acme")} {
		got, err := moduleName(arg)
		if err != nil {
			t.Errorf("moduleName(%q): %v", arg, err)
			continue
		}
		if got != "acme" {
			t.Errorf("moduleName(%q) = %q, want %q", arg, got, "acme")
		}
	}
}

// TestModuleNameRefusesSomethingUnusable: when the argument offers no name Go
// would accept, init has to say so. The alternative is a go.mod that fails at
// `go build`, with nothing pointing back at what produced it.
//
// "." and "" are deliberately not in this list: both name the directory init is
// run in, which is a perfectly good module name and is covered above.
func TestModuleNameRefusesSomethingUnusable(t *testing.T) {
	for _, dir := range []string{"/", `C:\`, "123sites", "site name", "sites/123"} {
		if got, err := moduleName(dir); err == nil {
			t.Errorf("moduleName(%q) = %q, want a refusal", dir, got)
		}
	}
}

// TestInitRejectsAProjectNameThatIsNotAModule covers the whole command: the error
// comes back from init rather than a broken go.mod being written.
func TestInitRejectsAProjectNameThatIsNotAModule(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "123sites")

	err := runInit([]string{dir}, nil)
	if err == nil {
		t.Fatal("init accepted a directory name that cannot be a module")
	}
	if !strings.Contains(err.Error(), "name") {
		t.Errorf("the error does not say what to do: %v", err)
	}
	// Nothing was written, so the directory is not left half-built.
	if entries, readErr := os.ReadDir(dir); readErr == nil && len(entries) > 0 {
		t.Errorf("a refused init left %d files behind", len(entries))
	}
}

// TestScaffoldedTemplatesCompose: the page extends the layout by name, which
// only works when both are in one set — the same set the site builds. The
// rendered result is covered in site; this is that the scaffold's own two files
// fit together.
func TestScaffoldedTemplatesCompose(t *testing.T) {
	base := scaffoldFile(t, "templates/base.html")
	home := scaffoldFile(t, "templates/home_page.html")
	set := template.New("…layouts…")
	if _, err := set.New("base.html").Parse(base); err != nil {
		t.Fatalf("the scaffolded layout does not parse: %v", err)
	}
	pageSet, err := set.Clone()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pageSet.New("home_page.html").Parse(home); err != nil {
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
		// The placeholder is what the template holds; the file written to disk has
		// the name in its place, which TestInitUsesTheSiteName checks.
		`<a class="topbar__brand" href="/">` + siteNameHolder + `</a>`,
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
		if !strings.Contains(base, want) {
			t.Errorf("the scaffolded document does not use %s", want)
		}
	}
	// The document carries no chrome of its own: a header, a nav or a footer is
	// something a project adds, not something it has to delete.
	for _, unwanted := range []string{"<header", "<nav", "<footer", "site-main"} {
		if strings.Contains(base, unwanted) {
			t.Errorf("the scaffolded document carries %s, which a project should add itself", unwanted)
		}
	}
	if !strings.Contains(home, `{{template "base.html" .}}`) {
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
		if !strings.Contains(home, want) {
			t.Errorf("the scaffolded home page does not use %s", want)
		}
	}
	// The scaffolded page type carries no fields of its own: BasePage is the title,
	// the slug, the URL and the SEO fields.
	if strings.Contains(scaffoldFile(t, "models/page.go.tmpl"), "Body") {
		t.Error("the scaffolded page type should have no fields beyond BasePage")
	}

	// The head reads the fields it shows, rather than reaching for a helper: a page
	// type's methods are callable from a template, arguments and all, so this is a
	// choice about what the scaffold shows, not a limit of the engine.
	if strings.Contains(base, "EffectiveMetaTitle") {
		t.Error("the scaffolded head should read the fields it shows")
	}
}

// TestInitWritesTheSite: the scaffold writes the files the project needs, with the
// .tmpl suffix off and the placeholders gone.
func TestInitWritesTheSite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	for _, want := range []string{
		"go.mod",
		"main.go",
		filepath.Join("models", "page.go"),
		filepath.Join("templates", "base.html"),
		filepath.Join("templates", "home_page.html"),
		filepath.Join("static", "style.css"),
		filepath.Join("static", "gotail-mark.svg"),
		filepath.Join("static", "github-mark.svg"),
	} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("the scaffold did not write %s: %v", want, err)
		}
	}
	// No file may keep its .tmpl suffix: those are the source tree's, not a
	// project's.
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(path, scaffoldSuffix) {
			t.Errorf("the scaffold wrote a %s file: %s", scaffoldSuffix, path)
		}
		return nil
	})

	// The mark is an SVG the page points at, not something the page inlines.
	mark, err := os.ReadFile(filepath.Join(dir, "static", "gotail-mark.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(mark), "<svg") {
		t.Error("the scaffolded mark is not an SVG")
	}
	// The template the scaffolded page type names has to be the file written.
	if !strings.Contains(scaffoldFile(t, "models/page.go.tmpl"), `"templates/home_page.html"`) {
		t.Error("the scaffolded page type points at a template the scaffold does not write")
	}
	// The stylesheet is served at /static/* and is not a template.
	stylesheet := scaffoldFile(t, "static/style.css")
	if !strings.Contains(stylesheet, "--measure") {
		t.Error("the scaffolded stylesheet is empty or not the one written")
	}
	if strings.Contains(stylesheet, "{{") {
		t.Error("the stylesheet is static: it must not contain template actions")
	}
}

// TestSecretKeyIsGenerated: a scaffolded project gets a secret of its own, random
// and long enough to be worth having, rather than a placeholder every project
// shares.
func TestSecretKeyIsGenerated(t *testing.T) {
	one := filepath.Join(t.TempDir(), "one")
	two := filepath.Join(t.TempDir(), "two")
	for _, dir := range []string{one, two} {
		if err := runInit([]string{dir}, nil); err != nil {
			t.Fatalf("runInit: %v", err)
		}
	}
	secretOf := func(dir string) string {
		t.Helper()
		main, err := os.ReadFile(filepath.Join(dir, "main.go"))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`SecretKey:\s+"([^"]+)"`).FindStringSubmatch(string(main))
		if m == nil {
			t.Fatalf("main.go carries no secret key:\n%s", main)
		}
		return m[1]
	}
	first, second := secretOf(one), secretOf(two)

	if first == second {
		t.Error("two projects were given the same secret")
	}
	if first == "change-me" || first == "" {
		t.Errorf("the secret is a placeholder: %q", first)
	}
	// Raw URL encoding of 64 bytes: no padding, nothing that needs escaping in a
	// Go string or a shell.
	raw, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil {
		t.Fatalf("the secret is not the encoding it claims: %v", err)
	}
	if len(raw) != secretKeyBytes {
		t.Errorf("the secret carries %d bytes, want %d", len(raw), secretKeyBytes)
	}
	// The file it lands in has to parse as Go, whatever the secret contains.
	main, err := os.ReadFile(filepath.Join(one, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "main.go", main, 0); err != nil {
		t.Errorf("the scaffolded main.go does not parse: %v", err)
	}
}
