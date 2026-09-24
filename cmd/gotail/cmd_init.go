package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

// runInit scaffolds a new GoTail project in ./name: go.mod, a plain main.go
// that builds the app from an explicit gotail.Config with the project's page
// types registered, a models package with one page type, and its template. The scaffolded
// go.mod references the framework
// as a local replace when running from a checkout, or as a plain require of
// the published version when this CLI was installed from a released module.
func runInit(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: gotail init <name>")
	}
	name := args[0]

	entries, err := os.ReadDir(name)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("%q already exists and is not empty", name)
	}

	root, modulePath, version, err := frameworkRoot()
	if err != nil {
		return err
	}

	files := map[string]string{
		"go.mod":                           goModTemplate(name, modulePath, version, root),
		"main.go":                          mainTemplate(name, modulePath),
		filepath.Join("models", "page.go"): pageTemplate(modulePath),
		filepath.Join("templates", "home_page.html"): homePageHTML,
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
func mainTemplate(name, modulePath string) string {
	if modulePath == "" {
		modulePath = frameworkModule
	}
	return fmt.Sprintf(`package main

import (
	"log"

	"%[1]s"
	"%[2]s/models"
)

func main() {
	app, err := gotail.New(gotail.Config{
		DatabaseURL: "gotail.db",
		SiteName:    "My Site",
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
	Body          string `+bt+`json:"body" gorm:"size:2000;index"`+bt+`
}

func (p HomePage) ContentType() string          { return "models.HomePage" }
func (p HomePage) TemplatePath() string 		{ return "templates/home_page.html" }
func (p HomePage) AllowedParentTypes() []string { return nil }
func (p HomePage) AllowedChildTypes() []string  { return nil }
// GetBasePage exposes the embedded BasePage to the core code; PageInterface cannot access fields directly.
func (p *HomePage) GetBasePage() *page.BasePage { return &p.BasePage }
`, modulePath)
}

// homePageHTML is the example public template: plain HTML with {{ }} actions,
// executed with the page as data.
const homePageHTML = `<html>
<head><title>{{.Title}}</title></head>
<body>
<p>{{.Body}}</p>
</body>
</html>
`
