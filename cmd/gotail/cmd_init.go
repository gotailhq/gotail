package main

import (
	"bufio"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
)

// scaffold is the project that `gotail init` writes.
//
//go:embed all:template
var scaffold embed.FS

// scaffoldRoot is the directory of the built-in files inside scaffold.
const scaffoldRoot = "template"

// scaffoldSuffix is dropped when a file is written. It keeps Go from compiling the
// template's source and from seeing its go.mod as a second module.
const scaffoldSuffix = ".tmpl"

// Placeholders in scaffolded files. The Quoted ones become a Go string literal, so that a
// value with a quote or a backslash cannot break the source.
const (
	namePlaceholder      = "[[Project]]"
	modulePlaceholder    = "[[Module]]"
	siteNameHolder       = "[[SiteName]]"
	siteNameQuotedHolder = "[[SiteNameQuoted]]"
	secretKeyHolder      = "[[SecretKey]]"
	secretKeyQuoted      = "[[SecretKeyQuoted]]"
	frameworkHolder      = "[[Framework]]"
	replaceLineHolder    = "[[Replace]]"
)

// runInit scaffolds a new GoTail project. Without a template it uses the one that args
// name, or the built-in one.
func runInit(args []string, template fs.FS) error {
	name, siteName, templateArg, err := parseInitFlags(args)
	if err != nil {
		return err
	}
	if template == nil {
		if templateArg != "" {
			if template, err = resolveTemplateArg(templateArg); err != nil {
				return err
			}
			defer closeTemplate(template)
		} else if template, err = resolveTemplate(); err != nil {
			return err
		}
	}

	entries, err := os.ReadDir(name)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("%q already exists and is not empty", name)
	}

	// Ask in a terminal; a script gets the project's name instead.
	if siteName == "" {
		siteName = nameOrFallback(name)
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
	secretKey, err := newSecretKey()
	if err != nil {
		return err
	}
	replacements, err := scaffoldReplacements(name, siteName, secretKey, modulePath, version, root)
	if err != nil {
		return err
	}

	paths, err := templateFiles(template)
	if err != nil {
		return err
	}
	for _, path := range paths {
		body, err := fs.ReadFile(template, path)
		if err != nil {
			return err
		}
		rel := strings.TrimSuffix(path, scaffoldSuffix)
		content := fillPlaceholders(string(body), replacements)
		full := filepath.Join(name, filepath.FromSlash(rel))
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

// templateFiles lists the files to write, sorted.
func templateFiles(template fs.FS) ([]string, error) {
	var paths []string
	err := fs.WalkDir(template, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

// scaffoldReplacements returns the value of each placeholder.
func scaffoldReplacements(name, siteName, secretKey, modulePath, version, root string) (map[string]string, error) {
	if modulePath == "" {
		modulePath = frameworkModule
	}
	project, err := moduleName(name)
	if err != nil {
		return nil, err
	}
	// A local checkout has no version, so the project builds against it with a replace.
	framework := modulePath + " " + version
	replace := ""
	if version == "" {
		framework = modulePath + " v0.0.0"
		replace = "\n\nreplace " + modulePath + " => " + root
	}
	return map[string]string{
		namePlaceholder:      project,
		modulePlaceholder:    modulePath,
		siteNameHolder:       siteName,
		siteNameQuotedHolder: strconv.Quote(siteName),
		secretKeyHolder:      secretKey,
		secretKeyQuoted:      strconv.Quote(secretKey),
		frameworkHolder:      framework,
		replaceLineHolder:    replace,
	}, nil
}

// moduleName names the Go module after the last element of dir. For "." and ".." it uses
// the real directory's name.
func moduleName(dir string) (string, error) {
	if name, ok := nameFromPath(dir); ok {
		return name, nil
	}
	abs, err := filepath.Abs(dir)
	if err == nil {
		if name, ok := nameFromPath(abs); ok {
			return name, nil
		}
	}
	return "", fmt.Errorf("cannot tell what to name the module for %q: "+
		"run `gotail init <name>` with a name of its own", dir)
}

// nameOrFallback returns a site title for dir, which need not be a valid module name.
func nameOrFallback(dir string) string {
	if name, err := moduleName(dir); err == nil {
		return name
	}
	if base := filepath.Base(strings.TrimRight(dir, `/\`)); base != "" && base != "." && base != ".." {
		return base
	}
	return "GoTail"
}

// nameFromPath returns the last element of p if it can name a module.
func nameFromPath(p string) (string, bool) {
	base := filepath.Base(strings.TrimRight(p, `/\`))
	if base == "" || base == "." || base == ".." ||
		base == string(filepath.Separator) || strings.Trim(base, ".") == "" {
		return "", false
	}
	if !validModuleName(base) {
		return "", false
	}
	return base, true
}

// validModuleName reports whether init accepts name as a module name.
func validModuleName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case i > 0 && (r >= '0' && r <= '9' || r == '.' || r == '-'):
		default:
			return false
		}
	}
	return true
}

// secretKeyBytes is the number of random bytes in a scaffolded project's secret.
const secretKeyBytes = 64

// newSecretKey returns a random secret that needs no escaping in a Go string.
func newSecretKey() (string, error) {
	raw := make([]byte, secretKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generating a secret key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func fillPlaceholders(body string, values map[string]string) string {
	for holder, value := range values {
		body = strings.ReplaceAll(body, holder, value)
	}
	return body
}

// parseInitArgs is parseInitFlags without the template.
func parseInitArgs(args []string) (name, siteName string, err error) {
	name, siteName, _, err = parseInitFlags(args)
	return name, siteName, err
}

// parseInitFlags reads `<name> [--site-name <name>] [--template <where>]`.
func parseInitFlags(args []string) (name, siteName, template string, err error) {
	value := func(i *int, flag string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("%s needs a value", flag)
		}
		*i++
		return strings.TrimSpace(args[*i]), nil
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--site-name" || arg == "-site-name":
			if siteName, err = value(&i, "--site-name"); err != nil {
				return "", "", "", err
			}
		case arg == "--template" || arg == "-template":
			if template, err = value(&i, "--template"); err != nil {
				return "", "", "", err
			}
		case strings.HasPrefix(arg, "--site-name="):
			siteName = strings.TrimSpace(strings.TrimPrefix(arg, "--site-name="))
		case strings.HasPrefix(arg, "--template="):
			template = strings.TrimSpace(strings.TrimPrefix(arg, "--template="))
		case strings.HasPrefix(arg, "-"):
			return "", "", "", fmt.Errorf("unknown flag %q (usage: gotail init <name> [--site-name <name>] [--template <where>])", arg)
		default:
			if name != "" {
				return "", "", "", fmt.Errorf("usage: gotail init <name> [--site-name <name>] [--template <where>]")
			}
			name = arg
		}
	}
	if name == "" {
		return "", "", "", fmt.Errorf("usage: gotail init <name> [--site-name <name>] [--template <where>]")
	}
	return name, siteName, template, nil
}

// stdinIsTerminal reports whether somebody is there to answer a question.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// promptSiteName asks what the site is called. An empty answer means fallback.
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

// frameworkRoot finds the GoTail source for a new project. With an empty version the
// project uses root through a replace. GOTAIL_PATH overrides the search.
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
		// untrimmed source paths: walk up to go.mod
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
	// trimmed source paths: find the module in the module cache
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

// moduleCacheDir returns a module version's directory in the Go module cache.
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

// encodeModulePath writes each uppercase letter as the module cache does: 'A' as "!a".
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
