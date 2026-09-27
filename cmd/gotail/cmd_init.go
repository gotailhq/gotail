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

// scaffold is the project `gotail init` writes: real files under template/,
// embedded so the CLI carries them. Each file is written where it sits, with its
// name minus a .tmpl suffix, after the placeholders below are filled in.
//
//go:embed all:template
var scaffold embed.FS

// scaffoldRoot is the directory inside the embedded tree the built-in files come
// from. Templates brought by a project have no such wrapper, so the embedded one
// takes it off before anything else looks at it.
const scaffoldRoot = "template"

// scaffoldSuffix marks a file that is not part of the project as it stands: a Go
// file would otherwise be compiled in the framework's own tree, and a go.mod
// would make it a second module.
const scaffoldSuffix = ".tmpl"

// The placeholders a scaffolded file may use. They are written to be impossible
// to mistake for content, and impossible for content to contain.
//
// A value that lands inside a Go string literal uses the Quoted form: it is
// replaced with a quoted, escaped literal, so a project's own name — which is a
// path when the project is not given one — cannot break the file it is written
// into. The bare form is text, for a template or a stylesheet.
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

// runInit scaffolds a new GoTail project in ./name.
//
// The files come from template -- the embedded scaffold unless the project
// brought its own -- and every placeholder in them is filled in.
func runInit(args []string, template fs.FS) error {
	name, siteName, templateArg, err := parseInitFlags(args)
	if err != nil {
		return err
	}
	if template == nil {
		// A template named on the command line wins over whatever the caller
		// resolved, so `init` can be driven from a test and from the CLI alike.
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

	// The site's name goes into main.go and into the template that shows it. It is
	// asked for rather than assumed — every project wants its own name in the top
	// bar — but only when there is somebody to ask: a script or a CI run gets the
	// project's name instead of a prompt it cannot answer.
	if siteName == "" {
		// A name that cannot come from the directory cannot name the site either,
		// but the site name is free text: fall back to the project's directory so
		// the failure below is about the module, not about a missing title.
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

// templateFiles lists the files to write, in a stable order so a run reads the
// same as the last one.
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

// scaffoldReplacements answers what each placeholder becomes for one project.
func scaffoldReplacements(name, siteName, secretKey, modulePath, version, root string) (map[string]string, error) {
	if modulePath == "" {
		modulePath = frameworkModule
	}
	project, err := moduleName(name)
	if err != nil {
		return nil, err
	}
	// A published framework is required by version; a checkout is required at
	// v0.0.0 and pointed at with a replace, so the project builds against the tree
	// it was scaffolded from. The template writes its own blank line before the
	// replace, so an unused one leaves the file tidy rather than a gap.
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

// moduleName answers the Go module name for a project created at dir.
//
// The directory may be a path — `gotail init ./sites/acme`, or an absolute one —
// and a module name may not be: it is a path-like identifier, not a filesystem
// one. So the module is named after the directory's own name, and the path is
// only used to write files.
//
// A path that ends in `.` or `..` names the current or parent directory rather
// than a directory of its own, so there is no name in the argument to take: the
// path is resolved and the real directory's name is used. `gotail init .` in
// ~/sites/acme therefore names the module acme, which is what someone typing it
// means. When even that yields nothing usable the error says to name the project,
// rather than writing a go.mod that Go will refuse to read.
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

// nameOrFallback is moduleName for a use that has a sensible answer when the
// module name cannot be derived: the site's title, which is free text and only
// wants to be something rather than nothing.
func nameOrFallback(dir string) string {
	if name, err := moduleName(dir); err == nil {
		return name
	}
	if base := filepath.Base(strings.TrimRight(dir, `/\`)); base != "" && base != "." && base != ".." {
		return base
	}
	return "GoTail"
}

// nameFromPath takes the last element of a path, when that element is a directory
// name rather than a reference to one.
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

// validModuleName reports whether name can be a Go module path element. The rule
// is Go's: a letter or underscore first, then letters, digits, dots, underscores
// and dashes. A directory called `123sites` is a fine directory and not a fine
// module name, and finding that out from `go build` later is worse than being told
// to pass a name now.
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

// secretKeyBytes is the entropy behind a scaffolded project's secret. It matches
// the length Go's own examples of a signing key use, and is far past the point
// where guessing it is a concern.
const secretKeyBytes = 64

// newSecretKey generates a project's secret: random, from the system's
// cryptographic source, and encoded so it survives being written into a Go string
// literal and read back out.
func newSecretKey() (string, error) {
	raw := make([]byte, secretKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generating a secret key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// fillPlaceholders applies the replacements. A Quoted placeholder resolves to a
// Go string literal — quotes and escaping included — so the template writes that
// placeholder bare, exactly where a literal belongs.
func fillPlaceholders(body string, values map[string]string) string {
	for holder, value := range values {
		body = strings.ReplaceAll(body, holder, value)
	}
	return body
}

// parseInitArgs reads `init <name> [--site-name <name>] [--template <where>]`.
//
// The site's name is optional: leaving it out means the terminal is asked, and
// a run with no terminal takes the project's name instead. The template is
// optional too, and replaced entirely by whatever is named.
func parseInitArgs(args []string) (name, siteName string, err error) {
	name, siteName, _, err = parseInitFlags(args)
	return name, siteName, err
}

// parseInitFlags reads the whole command line, including the template it did not
// always have.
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
