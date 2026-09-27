package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// runInit scaffolds a new GoTail project in ./name: go.mod, a plain main.go
// that builds the app from an explicit gotail.Config with the project's page
// types registered, a models package with one page type, its template, and the
// stylesheet that template links. The scaffolded
// go.mod references the framework
// as a local replace when running from a checkout, or as a plain require of
// the published version when this CLI was installed from a released module.
func runInit(args []string) error {
	name, siteName, err := parseInitArgs(args)
	if err != nil {
		return err
	}

	entries, err := os.ReadDir(name)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("%q already exists and is not empty", name)
	}

	// The site's name goes into main.go and into the template that shows it. It is
	// asked for rather than assumed — every project wants its own name in the top
	// bar — but only when there is somebody to ask: a script or a CI run gets the
	// project's name instead of a prompt it cannot answer.
	if siteName == "" {
		siteName = name
		if stdinIsTerminal() {
			answer, err := promptSiteName(os.Stdin, os.Stdout, siteName)
			if err != nil {
				return err
			}
			siteName = answer
		}
	}

	root, modulePath, version, err := frameworkRoot()
	if err != nil {
		return err
	}

	files := map[string]string{
		"go.mod":                                goModTemplate(name, modulePath, version, root),
		"main.go":                               mainTemplate(name, modulePath, siteName),
		filepath.Join("models", "page.go"):      pageTemplate(modulePath),
		filepath.Join("templates", "base.html"): baseTemplateHTML,
		filepath.Join("templates", "home_page.html"): namedHomePageHTML(siteName),
		filepath.Join("static", "style.css"):         siteCSS,
		filepath.Join("static", "gotail-mark.svg"):   markSVG,
		filepath.Join("static", "github-mark.svg"):   githubMarkSVG,
	}
	for path, content := range files {
		full := filepath.Join(name, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stdout, "wrote %s\n", full)
	}
	fmt.Fprintf(os.Stdout, "\nNext steps:\n  cd %s\n  go mod tidy\n  go run .        # on first start it prints a one-time setup link —\n                    # open it in your browser to create the first admin\n", name)
	return nil
}

// parseInitArgs reads `init <name> [--site-name <name>]`.
//
// The site's name is optional: leaving it out means the terminal is asked, and
// a run with no terminal takes the project's name instead.
func parseInitArgs(args []string) (name, siteName string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--site-name" || arg == "-site-name":
			if i+1 >= len(args) {
				return "", "", fmt.Errorf("--site-name needs a value")
			}
			siteName = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--site-name="):
			siteName = strings.TrimSpace(strings.TrimPrefix(arg, "--site-name="))
		case strings.HasPrefix(arg, "-"):
			return "", "", fmt.Errorf("unknown flag %q (usage: gotail init <name> [--site-name <name>])", arg)
		default:
			if name != "" {
				return "", "", fmt.Errorf("usage: gotail init <name> [--site-name <name>]")
			}
			name = arg
		}
	}
	if name == "" {
		return "", "", fmt.Errorf("usage: gotail init <name> [--site-name <name>]")
	}
	return name, siteName, nil
}

// stdinIsTerminal reports whether the command was run by hand. A pipe or a
// redirect is a script, and a script cannot answer a question.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// promptSiteName asks what the site is called, offering fallback when Enter is
// pressed or nothing is typed.
func promptSiteName(in io.Reader, out io.Writer, fallback string) (string, error) {
	fmt.Fprintf(out, "\nWhat should the site be called? [%s] ", fallback)
	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && answer == "" {
		// A closed stdin on its own is not worth failing a scaffold over.
		return fallback, nil
	}
	if answer = strings.TrimSpace(answer); answer != "" {
		return answer, nil
	}
	return fallback, nil
}

// namedHomePageHTML is the scaffolded home page with the site's name in the place
// it is shown: the top bar.
//
// The name is written into the file rather than read from the configuration at
// render time, because a template is handed a page and nothing else. Renaming the
// site later therefore means editing this file — and main.go, where the admin's
// own title comes from — which the scaffold says plainly enough by showing the
// name as text.
func namedHomePageHTML(siteName string) string {
	return strings.ReplaceAll(homePageHTML, siteNamePlaceholder, siteName)
}

// siteNamePlaceholder marks where the site's name goes. It is written to be
// impossible to mistake for a name, and impossible for a name to contain: the
// scaffolded files have it replaced, and until then it reads as what it is.
const siteNamePlaceholder = "[[SiteName]]"

// frameworkRoot locates the GoTail framework source tree so a scaffolded
// project can reference it no matter where `gotail init` is run. It returns
// the filesystem root plus the module path and version when known: an empty
// version means "local checkout" (the scaffold uses a replace directive),
// while a real version means this CLI was installed from a published module
// (the scaffold requires that version directly). GOTAIL_PATH overrides
// discovery.
func frameworkRoot() (root, modulePath, version string, err error) {
	if p := os.Getenv("GOTAIL_PATH"); p != "" {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", "", "", err
		}
		return abs, "", "", nil
	}
	_, file, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(file) {
		// built with `go run` (untrimmed source paths): walk up to go.mod
		dir := filepath.Dir(file)
		for {
			if m, err := readModuleLine(filepath.Join(dir, "go.mod")); err == nil {
				return dir, m, "", nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// installed binary: source paths are trimmed to module-relative form, so
	// resolve the module from the build info inside the module cache
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Path != "" {
		v := bi.Main.Version
		if strings.HasPrefix(v, "v") && v != "v0.0.0" && v != "(devel)" {
			root, err := moduleCacheDir(bi.Main.Path, v)
			if err == nil {
				return root, bi.Main.Path, v, nil
			}
		}
	}
	return "", "", "", fmt.Errorf("could not locate the gotail framework source; set GOTAIL_PATH")
}

// readModuleLine extracts the module path from a go.mod file.
func readModuleLine(goModPath string) (string, error) {
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")), nil
		}
	}
	return "", fmt.Errorf("no module line in %s", goModPath)
}

// moduleCacheDir resolves a module path+version to its directory in the Go
// module cache (uppercase letters are encoded with a '!' prefix).
func moduleCacheDir(modulePath, version string) (string, error) {
	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMODCACHE: %w", err)
	}
	cache := strings.TrimSpace(string(out))
	dir := filepath.Join(cache, encodeModulePath(modulePath)+"@"+version)
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return "", fmt.Errorf("module %s@%s not found in the module cache", modulePath, version)
	}
	return dir, nil
}

// encodeModulePath applies Go's module-cache case encoding ('!' before each
// uppercase letter).
func encodeModulePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if 'A' <= r && r <= 'Z' {
			b.WriteRune('!')
			b.WriteRune(r + 32)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// goModTemplate emits the scaffolded go.mod: a plain require of the published
// framework version when known (installed CLI), otherwise a local replace to
// the checkout (go run from the framework tree).
func goModTemplate(name, modulePath, version, root string) string {
	if modulePath != "" && version != "" {
		return fmt.Sprintf(`module %s

go 1.26.0

require %s %s
`, name, modulePath, version)
	}
	mp := modulePath
	if mp == "" {
		mp = frameworkModule
	}
	return fmt.Sprintf(`module %s

go 1.26.0

require %s v0.0.0

replace %s => %s
`, name, mp, mp, root)
}

// mainTemplate scaffolds the project entry point — the Go equivalent of
// Django's manage.py: a plain main that builds the app from an explicit
// gotail.Config with the project's page types and snippets registered on it;
// run it with `go run .`.
//
// SiteName is the site's name as the admin chrome shows it. The scaffold puts the
// name in place of siteNamePlaceholder, quoted for Go, so a name with a quote in
// it lands as a valid string.
func mainTemplate(name, modulePath, siteName string) string {
	if modulePath == "" {
		modulePath = frameworkModule
	}
	body := fmt.Sprintf(`package main

import (
	"log"

	"%[1]s"
	"%[2]s/models"
)

func main() {
	app, err := gotail.New(gotail.Config{
		DatabaseURL: "gotail.db",
		SiteName:    [[SiteName]],
		SecretKey:   "change-me",
		MediaDir:    "media",
		StaticDir:   "static",
		BaseURL:     "",
	})
	if err != nil {
		log.Fatal(err)
	}

	app.RegisterPageType(&models.HomePage{})

	// Migrates what was registered, mounts the admin at /admin/* and the
	// public site at /* (incl. /media/*, /sitemap.xml, /robots.txt). A page
	// type with no TemplatePath would turn the public site off instead.
	app.Setup()

	if err := app.Run("localhost:8080"); err != nil {
		log.Fatal(err)
	}
}
`, modulePath, name)
	return strings.ReplaceAll(body, siteNamePlaceholder, strconv.Quote(siteName))
}

const bt = "`"

func pageTemplate(modulePath string) string {
	if modulePath == "" {
		modulePath = frameworkModule
	}
	return fmt.Sprintf(`package models

import (
	"%[1]s/core/page"
)

type HomePage struct {
	page.BasePage `+bt+`gorm:"embedded"`+bt+`
}

func (p HomePage) ContentType() string          { return "models.HomePage" }
func (p HomePage) TemplatePath() string 		{ return "templates/home_page.html" }
func (p HomePage) AllowedParentTypes() []string { return nil }
func (p HomePage) AllowedChildTypes() []string  { return nil }
`, modulePath)
}

// baseTemplateHTML is the scaffolded document: the head every page shares, and a
// body the page fills in. It deliberately carries no chrome of its own — a
// project's first page should not look like a blog it never asked for — so a
// header, a nav or a footer is something a project adds, not something it has to
// delete.
//
// The head is the SEO half: every field the admin's Promote tab edits, each
// falling back to something, so a page nobody has filled in still renders
// correctly.
//
// Two of the SEO helpers — EffectiveMetaTitle and EffectiveMetaDescription — take
// a fallback argument, and a template can only call a method that takes none, so
// the fallbacks are written out here instead of being asked of Go.
const baseTemplateHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{block "title" .}}{{.Title}}{{end}}</title>
<meta name="description" content="{{block "description" .}}{{.MetaDescription}}{{end}}">
{{if .NoIndex}}<meta name="robots" content="noindex, follow">{{end}}
{{if .CanonicalURL}}<link rel="canonical" href="{{.CanonicalURL}}">{{else}}<link rel="canonical" href="{{.GetAbsoluteURL}}">{{end}}
<meta property="og:title" content="{{block "og_title" .}}{{if .OGTitle}}{{.OGTitle}}{{else}}{{.MetaTitle}}{{end}}{{end}}">
<meta property="og:description" content="{{block "og_description" .}}{{if .OGDescription}}{{.OGDescription}}{{else}}{{.MetaDescription}}{{end}}{{end}}">
<meta property="og:type" content="{{block "og_type" .}}website{{end}}">
<meta property="og:url" content="{{if .CanonicalURL}}{{.CanonicalURL}}{{else}}{{.GetAbsoluteURL}}{{end}}">
<link rel="stylesheet" href="/static/style.css">
{{block "head" .}}{{end}}
</head>
<body>
{{block "topbar" .}}{{end}}
{{block "body" .}}{{end}}
</body>
</html>
`

// homePageHTML is the scaffolded first page: a landing screen saying the project
// is running and where to go next. Replacing it is the first thing a project
// does, so it is plain HTML with one class per part and nothing to unwind.
//
// The top bar names the site: the name given at init is written in its place. It
// is a name, not a link to the page under it — the page you are already on is not
// somewhere to go.
//
// It also reads a field of the page it is given, {{.Title}}, which is the one
// thing worth showing: a page type's fields reach the template by name.
const homePageHTML = `{{define "title"}}{{if .MetaTitle}}{{.MetaTitle}}{{else}}{{.Title}}{{end}}{{end}}

{{define "topbar"}}
<a class="topbar__brand" href="/">[[SiteName]]</a>
<a class="topbar__github" href="https://github.com/gotailhq/gotail" aria-label="GoTail on GitHub">
<img src="/static/github-mark.svg" alt="" width="20" height="20">
</a>
{{end}}

{{define "body"}}
<main class="landing">
<img class="landing__mark" src="/static/gotail-mark.svg" alt="" width="132" height="122">
<h1 class="landing__title">Welcome to your new GoTail project!</h1>
<p class="landing__lede">You are currently on <span class="landing__here">{{.Title}}</span>. If you are unsure what to do next, visit the <a href="https://github.com/gotailhq/gotail#readme">documentation</a>. The admin is available at <a href="/admin/">/admin/</a>.</p>
</main>
{{end}}

{{template "base.html" .}}
`

// siteCSS is the stylesheet the scaffolded pages link to: the landing screen, and
// the typography a page of content needs once the project has one. It is
// deliberately small — light and dark, nothing to undo.
const siteCSS = `:root {
  color-scheme: light dark;
  --bg: #ffffff;
  --fg: #111827;
  --muted: #6b7280;
  --line: #e5e7eb;
  --accent: #2563eb;
  --card: rgba(127, 127, 127, 0.06);
  --measure: 42rem;
}

@media (prefers-color-scheme: dark) {
  :root {
    --bg: #0b0d10;
    --fg: #f3f4f6;
    --muted: #9ca3af;
    --line: #1f2937;
    --accent: #60a5fa;
  }
}

* {
  box-sizing: border-box;
}

body {
  background: var(--bg);
  color: var(--fg);
  display: flex;
  flex-direction: column;
  font: 17px/1.65 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
  margin: 0;
  min-height: 100vh;
  -webkit-font-smoothing: antialiased;
}

a {
  color: var(--accent);
}

/* The landing screen: a top bar, and the welcome centered in what is left. */
.topbar {
  align-items: center;
  border-bottom: 1px solid var(--line);
  display: flex;
  justify-content: space-between;
  padding: 1rem clamp(1rem, 5vw, 3rem);
}

.topbar__brand {
  color: inherit;
  font-style: italic;
  font-weight: 600;
  text-decoration: none;
}

.topbar__github {
  display: flex;
  /* White, as drawn: the top bar is dark in the project's theme. */
}

@media (prefers-color-scheme: light) {
  .topbar__github {
    filter: invert(1);
  }
}

.topbar__github img {
  display: block;
  height: auto;
}

.landing {
  align-content: center;
  flex: 1;
  margin: 0 auto;
  max-width: 46rem;
  /* The deeper bottom padding lifts the block, so the heading lands on the
     middle of the screen rather than the mark above it. */
  padding: clamp(2rem, 6vw, 4rem) clamp(1rem, 5vw, 3rem) 16vh;
  text-align: center;
  width: 100%;
}

.landing__mark {
  display: block;
  height: auto;
  margin: 0 auto 1.5rem;
  max-width: 100%;
}

/* The page you are already on is named, not linked: it is not somewhere to go. */
.landing__here {
  color: var(--fg);
  font-style: italic;
}

.landing__title {
  font-size: clamp(1.5rem, 3.5vw, 2rem);
  letter-spacing: -0.02em;
  line-height: 1.2;
  margin: 0 0 1rem;
}

.landing__lede {
  color: var(--muted);
  margin: 0 auto 0.75rem;
  max-width: 34rem;
}

.landing__lede:last-child {
  margin-bottom: 0;
}

/* A page of content, once the project has one. */
.page-body {
  margin: 0 auto;
  max-width: var(--measure);
  padding: clamp(2rem, 6vw, 4rem) clamp(1rem, 4vw, 3rem);
}

.page-body > :first-child {
  margin-top: 0;
}

.page-body img {
  height: auto;
  max-width: 100%;
}

h1 {
  font-size: clamp(1.75rem, 4vw, 2.5rem);
  letter-spacing: -0.02em;
  line-height: 1.15;
  margin: 0 0 1rem;
}

blockquote {
  border-left: 3px solid var(--line);
  color: var(--muted);
  margin: 1.5rem 0;
  padding-left: 1rem;
}

code {
  background: var(--card);
  border-radius: 0.25rem;
  padding: 0.1rem 0.35rem;
}

@media (prefers-reduced-motion: no-preference) {
  a {
    transition: border-color 0.15s ease, opacity 0.15s ease;
  }
}
`
