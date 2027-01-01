package main

import (
	"encoding/base64"
	"go/parser"
	"go/token"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/internal/terminal"
)

func TestWhatComesAfterInit(t *testing.T) {
	var said strings.Builder
	sayWhatIsNext(terminal.To(&said), "The Harbour Post", "my harbour")
	want := `
The Harbour Post is in the folder my harbour.

Start it:

  cd "my harbour"
  go mod tidy
  go run .

Then open the link that it shows, and create your account.

`
	if said.String() != want {
		t.Errorf("it says\n%s\nand not\n%s", &said, want)
	}
}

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
		name, siteName, _, err := parseInitFlags(tc.args)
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

func TestInitHelpIsNoError(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runInit([]string{"-h"}); err != nil {
		t.Errorf("gotail init -h: %v", err)
	}
	if files, _ := os.ReadDir("."); len(files) > 0 {
		t.Errorf("it made %v", files)
	}
}

func TestPromptSiteName(t *testing.T) {
	for _, tc := range []struct{ typed, want string }{
		{"Acme\n", "Acme"},
		{"  Acme  \n", "Acme"},
		{"\n", "mysite"},
		{"", "mysite"},
	} {
		var out strings.Builder
		if got := promptSiteName(strings.NewReader(tc.typed), terminal.To(&out), "mysite"); got != tc.want {
			t.Errorf("typed %q: got %q, want %q", tc.typed, got, tc.want)
		}
		if !strings.Contains(out.String(), "[mysite]") {
			t.Errorf("the question does not offer the fallback: %q", out.String())
		}
	}
}

func TestInitUsesTheSiteName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir, "--site-name", "Acme"}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), `SiteName:  "Acme"`) {
		t.Errorf("main.go does not carry the site's name:\n%s", main)
	}
	// Quotes in the name must be escaped in the Go source.
	dir2 := filepath.Join(t.TempDir(), "other")
	if err := runInit([]string{dir2, "--site-name", `He said "hi" <b>`}); err != nil {
		t.Fatalf("runInit with punctuation: %v", err)
	}
	main2, err := os.ReadFile(filepath.Join(dir2, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main2), `SiteName:  "He said \"hi\" <b>"`) {
		t.Errorf("a name with quotes is not escaped for Go:\n%s", main2)
	}
}

func TestScaffoldedFilesCarryNoPlaceholder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir, "--site-name", "Acme"}); err != nil {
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

// scaffoldFile reads one file from the embedded template.
func scaffoldFile(t *testing.T, path string) string {
	t.Helper()
	b, err := scaffold.ReadFile(scaffoldRoot + "/" + path)
	if err != nil {
		t.Fatalf("reading the scaffolded %s: %v", path, err)
	}
	return string(b)
}

func TestInitIntoAPathNamesTheModuleAfterTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sites", "acme")
	if err := runInit([]string{dir}); err != nil {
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

func TestInitWithoutASiteNameTakesTheDirectoryName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sites", "acme")
	if err := runInit([]string{dir}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), `SiteName:  "acme"`) {
		t.Errorf("the site is not named after the directory:\n%s", main)
	}
}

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
		if strings.Contains(tc.dir, `\`) && filepath.Separator == '/' {
			continue // a path on Windows only
		}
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

func TestModuleNameRefusesSomethingUnusable(t *testing.T) {
	for _, dir := range []string{"/", `C:\`, "123sites", "site name", "sites/123"} {
		if got, err := moduleName(dir); err == nil {
			t.Errorf("moduleName(%q) = %q, want a refusal", dir, got)
		}
	}
}

func TestInitSaysWhichNameAProjectCannotHave(t *testing.T) {
	for name, want := range map[string]string{
		"123sites":   `"123sites" cannot be the name of a project. Take letters, digits, dots, - and _, and begin with a letter, such as my-site.`,
		"My Site":    `"My Site" cannot be the name of a project.`,
		"Müller":     `"Müller" cannot be the name of a project.`,
		"image":      `"image" cannot be the name of a project, because Go itself uses it. Take another one, such as my-image.`,
		"cmd":        "such as my-cmd",
		"Image":      `"Image" cannot be the name of a project, because Go itself uses it.`,
		"mod":        `because Go itself uses it. Take another one, such as my-mod.`,
		"toolchain":  `because Go itself uses it.`,
		"con.site":   `"con.site" cannot be the name of a project, because Windows itself uses it. Take another one, such as my-con.site.`,
		"gotail.org": `because GoTail itself uses it.`,
	} {
		dir := filepath.Join(t.TempDir(), name)
		if err := runInit([]string{dir}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: it says %v, want %s", name, err, want)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%s: a refused init has made the folder", name)
		}
	}
}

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

	var sb strings.Builder
	data := page.BasePage{Title: "My Site"}
	if err := pageSet.ExecuteTemplate(&sb, "home_page.html", data); err != nil {
		t.Fatalf("rendering the scaffolded home page: %v", err)
	}
	rendered := sb.String()
	if os.Getenv("GOTAIL_SHOW_SCAFFOLD") != "" {
		t.Logf("rendered:\n%s", rendered)
	}
	for _, want := range []string{
		"<title>My Site</title>",
		"In the admin it is the page “My Site”.",
		`href="/admin/">Open the admin</a>`,
		`href="https://gotail.org/tutorial/">Start the tutorial</a>`,
		`href="/static/welcome.css"`,
		"<!doctype html>",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("the rendered home page is missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "{{") {
		t.Errorf("an action was left unrendered:\n%s", rendered)
	}
	if strings.Contains(rendered, "<!--") {
		t.Errorf("the scaffolded page carries a comment a visitor can read:\n%s", rendered)
	}

	for _, want := range []string{
		`{{block "title" .}}`,
		`{{block "body" .}}`,
		`{{or .MetaTitle .Title}}`,
		`{{.MetaDescription}}`,
		`{{or .CanonicalURL .AbsoluteURL}}`,
		`{{if .NoIndex}}`,
		`{{or .OGTitle .MetaTitle .Title}}`,
		`{{or .OGDescription .MetaDescription}}`,
		`{{with .OGImageURL}}`,
		`rel="canonical"`,
		`content="noindex, follow"`,
		`property="og:`,
	} {
		if !strings.Contains(base, want) {
			t.Errorf("the scaffolded document does not use %s", want)
		}
	}
	for _, unwanted := range []string{"<header", "<nav", "<footer", "site-main"} {
		if strings.Contains(base, unwanted) {
			t.Errorf("the scaffolded document carries %s, which a project should add itself", unwanted)
		}
	}
	if !strings.Contains(home, `{{template "base.html" .}}`) {
		t.Error(`the page template does not invoke "base.html"`)
	}
	for _, want := range []string{
		`{{define "body"}}`,
		`href="/admin/"`,
		`{{.Title}}`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("the scaffolded home page does not use %s", want)
		}
	}
	if strings.Contains(scaffoldFile(t, "models/page.go.tmpl"), "Body") {
		t.Error("the scaffolded page type should have no fields beyond BasePage")
	}

	if strings.Contains(base, "EffectiveMetaTitle") {
		t.Error("the scaffolded head should read the fields it shows")
	}
}

func TestInitWritesTheSite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	for _, want := range []string{
		"go.mod",
		"main.go",
		"embed.go",
		filepath.Join("models", "page.go"),
		filepath.Join("templates", "base.html"),
		filepath.Join("templates", "home_page.html"),
		filepath.Join("static", "welcome.css"),
		filepath.Join("static", "welcome.svg"),
	} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("the scaffold did not write %s: %v", want, err)
		}
	}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(path, scaffoldSuffix) {
			t.Errorf("the scaffold wrote a %s file: %s", scaffoldSuffix, path)
		}
		return nil
	})

	drawings := scaffoldFile(t, "static/welcome.svg")
	shown := regexp.MustCompile(`src="/static/welcome\.svg#(\w+)"`).FindAllStringSubmatch(scaffoldFile(t, "templates/home_page.html"), -1)
	if len(shown) == 0 {
		t.Error("the welcome page shows no drawing")
	}
	for _, m := range shown {
		if !strings.Contains(drawings, `<view id="`+m[1]+`"`) {
			t.Errorf("welcome.svg has no drawing %q", m[1])
		}
	}
	if !strings.Contains(scaffoldFile(t, "models/page.go.tmpl"), `"templates/home_page.html"`) {
		t.Error("the scaffolded page type points at a template the scaffold does not write")
	}
}

// go:embed alone leaves out the files whose names begin with _ or a dot, and they would be missing only on the server.
func TestEveryTemplateAndStyleOfANewProjectIsPacked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mysite")
	if err := runInit([]string{dir}); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	want := []string{"static/.hidden.css", "static/welcome.css", "static/welcome.svg", "templates/_card.html", "templates/base.html", "templates/home_page.html"}
	for _, own := range []string{want[0], want[3]} {
		if err := os.WriteFile(filepath.Join(dir, own), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := exec.Command("go", "list", "-e", "-find", "-f", `{{join .EmbedFiles "\n"}}`, ".")
	list.Dir = dir
	out, err := list.CombinedOutput()
	if got := strings.Fields(string(out)); err != nil || !slices.Equal(got, want) {
		t.Errorf("the program has %q, want %q (%v)", got, want, err)
	}
}

func TestTheScaffoldHasTheStaticFilesThatItsTemplatesUse(t *testing.T) {
	used := map[string]bool{}
	templates := scaffoldFile(t, "templates/base.html") + scaffoldFile(t, "templates/home_page.html")
	for _, m := range regexp.MustCompile(`"/static/([\w.-]+)`).FindAllStringSubmatch(templates, -1) {
		used[m[1]] = true
		scaffoldFile(t, "static/"+m[1])
	}
	files, err := scaffold.ReadDir(scaffoldRoot + "/static")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !used[f.Name()] {
			t.Errorf("no template uses static/%s", f.Name())
		}
	}
}

func TestTheWelcomePageAndTheAdminShareDayAndNight(t *testing.T) {
	const choice = "gotail.theme"
	admin, err := os.ReadFile("../../frontend/public/assets/theme.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(admin), choice) || !strings.Contains(scaffoldFile(t, "templates/home_page.html"), choice) {
		t.Errorf("they do not both use %s", choice)
	}
}

func TestGoTailIsHappyWithANewSecretKey(t *testing.T) {
	printed := map[string]bool{}
	for range 3 {
		key := newSecretKey()
		if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(key) {
			t.Fatalf("it needs quotes: %q", key)
		}
		if len(key) < gotail.SecretKeyMinLength {
			t.Errorf("GoTail would warn about a key of %d characters", len(key))
		}
		printed[key] = true
	}
	if len(printed) != 3 {
		t.Error("a key was printed twice")
	}
}

func TestSecretKeyIsGenerated(t *testing.T) {
	one := filepath.Join(t.TempDir(), "one")
	two := filepath.Join(t.TempDir(), "two")
	for _, dir := range []string{one, two} {
		if err := runInit([]string{dir}); err != nil {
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
	raw, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil {
		t.Fatalf("the secret is not the encoding it claims: %v", err)
	}
	if len(raw) != secretKeyBytes {
		t.Errorf("the secret carries %d bytes, want %d", len(raw), secretKeyBytes)
	}
	main, err := os.ReadFile(filepath.Join(one, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "main.go", main, 0); err != nil {
		t.Errorf("the scaffolded main.go does not parse: %v", err)
	}
}

func TestSourceOfTheFramework(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "gotailhq")
	for _, name := range []string{"gotail@v1.2.0", "gotail"} {
		if err := os.MkdirAll(filepath.Join(cache, name, "cmd", "gotail"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cache, name, "go.mod"), []byte("module example.com/gotail\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"gotail@v1.2.0": "v1.2.0", "gotail": ""} {
		root, module, version, ok := sourceOf(filepath.Join(cache, name, "cmd", "gotail", "cmd_init.go"))
		if !ok || module != "example.com/gotail" || version != want || filepath.Base(root) != name {
			t.Errorf("in %s: %q %q %q %v, want version %q", name, root, module, version, ok, want)
		}
	}
}

func TestReplaceLineCanHoldASpace(t *testing.T) {
	for root, want := range map[string]string{
		`C:\src\gotail`:    `=> C:\src\gotail`,
		`C:\my src\gotail`: `=> "C:\\my src\\gotail"`,
		"/home/ann/(new)":  `=> "/home/ann/(new)"`,
	} {
		values, err := scaffoldReplacements("acme", "Acme", "key", "", "", root)
		if err != nil || !strings.HasSuffix(values[replaceLineHolder], want) {
			t.Errorf("replace line for %q = %q, %v, want it to end with %s", root, values[replaceLineHolder], err, want)
		}
	}
}

// Windows leaves the dot out of the name of the folder, where Go refuses it.
func TestAModuleDoesNotEndWithADot(t *testing.T) {
	if name, err := moduleName(filepath.Join(t.TempDir(), "site.")); err == nil && name != "site" {
		t.Errorf("the module is called %q", name)
	}
}
