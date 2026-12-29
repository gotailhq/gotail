package main

import (
	"bufio"
	"cmp"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gotail.org/internal/terminal"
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

// runInit scaffolds a new GoTail project.
func runInit(args []string) error {
	name, siteName, where, err := parseInitFlags(args)
	if errors.Is(err, flag.ErrHelp) {
		printUsage(os.Stdout)
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := moduleName(name); err != nil {
		return err
	}
	template, done, err := openTemplate(where)
	if err != nil {
		return err
	}
	defer done()

	entries, err := os.ReadDir(name)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("%q already exists and is not empty", name)
	}

	// Ask in a terminal; a script gets the project's name instead. So does somebody who has pasted more lines, or the next one
	// would be the answer.
	if siteName == "" {
		siteName = nameOrFallback(name)
		if stdinIsTerminal() && !terminal.IsMoreWaiting(os.Stdin) {
			siteName = promptSiteName(os.Stdin, terminal.To(os.Stdout), siteName)
		}
	}

	root, modulePath, version, err := frameworkRoot()
	if err != nil {
		return err
	}
	replacements, err := scaffoldReplacements(name, siteName, newSecretKey(), modulePath, version, root)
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
	}
	sayWhatIsNext(terminal.To(os.Stdout), siteName, name)
	return nil
}

func sayWhatIsNext(out terminal.Out, siteName, folder string) {
	tick := ""
	if out.IsTerminal {
		tick = out.In(terminal.Green, terminal.Tick) + " "
	}
	in := folder
	if strings.Contains(in, " ") {
		in = `"` + in + `"`
	}
	out.Print("\n" + tick + out.In(terminal.Bold, siteName) + " is in the folder " + out.In(terminal.Bold, folder) + ".\n\nStart it:\n\n")
	for _, command := range []string{"cd " + in, "go mod tidy", "go run ."} {
		out.Print("  " + out.In(terminal.Cyan, command) + "\n")
	}
	out.Print("\nThen open the link that it shows, and create your account.\n\n")
}

// templateFiles lists the files to write, sorted.
func templateFiles(template fs.FS) ([]string, error) {
	var paths []string
	err := fs.WalkDir(template, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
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
		if strings.ContainsAny(root, " \t'`,()[]{}") {
			root = strconv.Quote(root)
		}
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
	name, ok := nameFromPath(dir)
	if abs, err := filepath.Abs(dir); !ok && err == nil {
		name, ok = nameFromPath(abs)
	}
	if !ok {
		return "", fmt.Errorf("%q cannot be the name of a project. Take letters, digits, dots, - and _, and begin with a letter, such as my-site.", name)
	}
	lower := strings.ToLower(name) // Windows and a Mac do not tell capitals apart
	first, _, _ := strings.Cut(lower, ".")
	owner := ""
	switch {
	case slices.Contains(strings.Fields(goNames), lower):
		owner = "Go"
	case slices.Contains(strings.Fields(windowsNames), first):
		owner = "Windows"
	case lower == "gotail.org":
		owner = "GoTail"
	}
	if owner != "" {
		return "", fmt.Errorf("%q cannot be the name of a project, because %s itself uses it. Take another one, such as my-%[1]s.", name, owner)
	}
	return name, nil
}

// goNames are the packages of Go, and the words that mean something to its commands.
const goNames = "all arena archive bufio builtin bytes cmd cmp compress container context crypto database debug embed encoding errors " +
	"expvar flag fmt go hash html image index io iter log maps math mime mod net os path plugin reflect regexp runtime simd slices sort std " +
	"strconv strings structs sync syscall testing text time tool toolchain unicode unique unsafe uuid vendor weak work"

// windowsNames are devices there, also with something behind a dot.
const windowsNames = "con prn aux nul com1 com2 com3 com4 com5 com6 com7 com8 com9 lpt1 lpt2 lpt3 lpt4 lpt5 lpt6 lpt7 lpt8 lpt9"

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

var moduleNames = regexp.MustCompile(`^[A-Za-z_]([A-Za-z0-9_.-]*[A-Za-z0-9_-])?$`)

// nameFromPath returns the last element of p, and whether it can name a module.
func nameFromPath(p string) (string, bool) {
	base := filepath.Base(strings.TrimRight(p, `/\`))
	return base, moduleNames.MatchString(base)
}

func fillPlaceholders(body string, values map[string]string) string {
	pairs := make([]string, 0, len(values)*2)
	for holder, value := range values {
		pairs = append(pairs, holder, value)
	}
	return strings.NewReplacer(pairs...).Replace(body)
}

// parseInitFlags reads `<name> [--site-name <name>] [--template <where>]`, in any order.
func parseInitFlags(args []string) (name, siteName, template string, err error) {
	const usage = "usage: gotail init <name> [--site-name <name>] [--template <where>]"
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&siteName, "site-name", "", "")
	flags.StringVar(&template, "template", "", "")
	for err = flags.Parse(args); err == nil && flags.NArg() > 0; err = flags.Parse(flags.Args()[1:]) {
		if name != "" {
			return "", "", "", errors.New(usage)
		}
		name = flags.Arg(0)
	}
	if err != nil {
		return "", "", "", fmt.Errorf("%w (%s)", err, usage)
	}
	if name == "" {
		return "", "", "", errors.New(usage)
	}
	return name, strings.TrimSpace(siteName), strings.TrimSpace(template), nil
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
func promptSiteName(in io.Reader, out terminal.Out, fallback string) string {
	out.Print("\nWhat should the site be called? " + out.In(terminal.Grey, "["+fallback+"]") + " ")
	answer, _ := bufio.NewReader(in).ReadString('\n') // a closed terminal is no answer
	return cmp.Or(strings.TrimSpace(answer), fallback)
}

// frameworkRoot finds the GoTail that a new project is to use: a published version, or
// else the local source at root. GOTAIL_PATH overrides the search.
func frameworkRoot() (root, modulePath, version string, err error) {
	if p := os.Getenv("GOTAIL_PATH"); p != "" {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", "", "", err
		}
		return abs, "", "", nil
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, modulePath, version, ok = sourceOf(file); ok {
			return root, modulePath, version, nil
		}
	}
	// A binary built with -trimpath does not know where its source was.
	if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") && !strings.HasSuffix(bi.Main.Version, "+dirty") {
		return "", bi.Main.Path, bi.Main.Version, nil
	}
	return "", "", "", fmt.Errorf("could not locate the gotail framework source; set GOTAIL_PATH")
}

// sourceOf finds the module that a source file belongs to. It has a version when it is in
// the module cache, in a directory such as "gotail@v1.2.0".
func sourceOf(file string) (root, modulePath, version string, ok bool) {
	if !filepath.IsAbs(file) {
		return "", "", "", false
	}
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		if m, err := readModuleLine(filepath.Join(dir, "go.mod")); err == nil {
			_, version, _ = strings.Cut(filepath.Base(dir), "@")
			return dir, m, version, true
		}
		if dir == filepath.Dir(dir) {
			return "", "", "", false
		}
	}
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
