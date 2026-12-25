package tests

import (
	"cmp"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/streamfield/blocks"
)

var docs = cmp.Or(os.Getenv("DOCS_CONTENT"), "../docs/content/")

func read(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

// fence is code in the docs. It writes a file, or a part of one: at="below BaseURL:".
type fence struct{ from, file, at, code string }

var (
	fences = regexp.MustCompile("(?ms)^```[\\w-]* *(\\{[^\\n]*\\})?\\n(.*?)^```$")
	file   = regexp.MustCompile(`file="([^"]+)"`)
	place  = regexp.MustCompile(`at="((?:[^"\\]|\\.)*)"`)
	router = regexp.MustCompile(`for="([^"]+)"`)
	weight = regexp.MustCompile(`(?m)^weight: (\d+)$`)
)

func (f fence) write(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(f.file))
	text, how, line := f.code, "", ""
	for _, word := range []string{"at the end", "above ", "below ", "in place of "} {
		if after, ok := strings.CutPrefix(f.at, word); ok {
			how, line = word, after
		}
	}
	if how != "" {
		lines := strings.SplitAfter(read(t, path), "\n")
		i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, line) })
		if i < 0 {
			t.Fatalf("%s: there is no line %q in %s", f.from, line, f.file)
		}
		switch how {
		case "at the end":
			lines = append(lines, "\n", f.code)
		case "above ":
			lines = slices.Insert(lines, i, f.code)
		case "below ":
			lines = slices.Insert(lines, i+1, f.code)
		default:
			end := i + 1
			for strings.HasSuffix(lines[i], "{\n") && lines[end-1] != "}\n" { // a whole declaration
				end++
			}
			lines = slices.Replace(lines, i, end, f.code)
		}
		text = strings.Join(lines, "")
	}
	if strings.HasSuffix(path, ".go") {
		tidy, err := format.Source([]byte(text))
		if err != nil || how == "" && string(tidy) != text {
			t.Fatalf("%s: %s is not as gofmt has it, %v\n%s", f.from, f.file, err, text)
		}
		text = string(tidy) // as the editor of a reader does
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// routers are those that some examples are for, with what they need.
var routers = []struct {
	name    string
	modules []string
}{
	{"net/http", nil},
	{"Gin", []string{"github.com/gin-gonic/gin@v1.12.0", "github.com/gin-contrib/cors@v1.7.12"}},
	{"chi", []string{"github.com/go-chi/chi/v5@v5.5.0", "github.com/go-chi/cors@v1.2.2"}},
	{"Echo", []string{"github.com/labstack/echo/v5@v5.5.0"}},
}

func follow(t *testing.T, dir, with string, pages ...string) {
	t.Helper()
	for _, page := range pages {
		for _, m := range fences.FindAllStringSubmatch(read(t, page), -1) {
			if is := router.FindStringSubmatch(m[1]); is != nil && is[1] != with {
				continue
			}
			if name := file.FindStringSubmatch(m[1]); name != nil {
				f := fence{from: page, file: name[1], code: m[2]}
				if at := place.FindStringSubmatch(m[1]); at != nil {
					f.at = strings.ReplaceAll(at[1], `\"`, `"`)
				}
				f.write(t, dir)
			}
		}
	}
	goIn(t, dir, "vet", "./...")
}

func goIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("go", args...)
	c.Dir, c.Env = dir, append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func inOrder(t *testing.T, pattern string) []string {
	t.Helper()
	pages, err := filepath.Glob(docs + pattern)
	if err != nil || len(pages) == 0 {
		t.Fatalf("no pages at %s: %v", pattern, err)
	}
	for i, page := range pages {
		if !strings.HasSuffix(page, ".md") {
			pages[i] = filepath.Join(page, "index.md") // it has pictures
		}
	}
	order := map[string]int{}
	for _, page := range pages {
		if m := weight.FindStringSubmatch(read(t, page)); m != nil {
			order[page], _ = strconv.Atoi(m[1])
		}
	}
	slices.SortFunc(pages, func(a, b string) int { return cmp.Compare(order[a], order[b]) })
	return pages
}

func TestTheCodeInTheDocsWorks(t *testing.T) {
	dir := cmp.Or(os.Getenv("TUTORIAL_DIR"), filepath.Join(t.TempDir(), "harbour"))
	goIn(t, "..", "run", "./cmd/gotail", "init", dir, "--site-name", "The Harbour Post")
	until, _ := strconv.Atoi(cmp.Or(os.Getenv("TUTORIAL_UNTIL"), "99"))
	with := cmp.Or(os.Getenv("TUTORIAL_ROUTER"), "net/http")
	chapters := inOrder(t, "tutorial/[a-z]*")
	for _, chapter := range chapters[:min(until, len(chapters))] {
		follow(t, dir, with, chapter)
	}
	if until < 99 {
		for _, r := range routers {
			if r.name == with && r.modules != nil {
				goIn(t, dir, append([]string{"get"}, r.modules...)...)
			}
		}
		if also := os.Getenv("TUTORIAL_ALSO"); also != "" {
			follow(t, dir, with, strings.Split(also, ",")...)
		}
		return
	}
	everything := append(inOrder(t, "guides/*"), inOrder(t, "reference/[a-z]*.md")...)
	for _, r := range routers {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			copied := filepath.Join(t.TempDir(), "harbour")
			if err := os.CopyFS(copied, os.DirFS(dir)); err != nil {
				t.Fatal(err)
			}
			if r.modules == nil {
				follow(t, copied, r.name, everything...)
				follow(t, copied, r.name, docs+"start/install.md")
				return
			}
			goIn(t, copied, append([]string{"get"}, r.modules...)...)
			follow(t, copied, r.name, docs+"guides/api.md", docs+"guides/previews/index.md")
		})
	}
}

// The switch above an example shows one router at a time, so every example needs all of them.
func TestExamplesForEveryRouter(t *testing.T) {
	text := read(t, docs+"guides/api.md") + read(t, docs+"guides/previews/index.md")
	var names []string
	for _, r := range routers {
		names = append(names, r.name)
	}
	var has []string
	end, examples := 0, 0
	check := func() {
		if has != nil && !slices.Equal(has, names) {
			t.Errorf("an example is for %v, want %v", has, names)
		}
		has = nil
	}
	for _, m := range fences.FindAllStringSubmatchIndex(text, -1) {
		if strings.TrimSpace(text[end:m[0]]) != "" {
			check()
		}
		end = m[1]
		if is := router.FindStringSubmatch(text[m[0]:m[1]]); is == nil {
			check()
		} else if len(has) == 0 || has[len(has)-1] != is[1] {
			has, examples = append(has, is[1]), examples+1
		}
	}
	check()
	if examples == 0 {
		t.Error("there are no examples for a router")
	}
}

func headings(t *testing.T, page string) []string {
	t.Helper()
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^### (.+)$`).FindAllStringSubmatch(read(t, docs+page), -1) {
		names = append(names, strings.Split(m[1], ", ")...)
	}
	return names
}

func TestTheReferenceIsComplete(t *testing.T) {
	config := read(t, docs+"reference/configuration.md")
	for _, f := range reflect.VisibleFields(reflect.TypeFor[gotail.Config]()) {
		goType := strings.Replace(f.Type.String(), "interface {}", "any", 1)
		if !regexp.MustCompile("(?m)^### " + f.Name + "\n\n`" + regexp.QuoteMeta(goType) + "(, required)?`$").MatchString(config) {
			t.Errorf("the settings lack %s, or its type is not %s", f.Name, goType)
		}
		if !strings.Contains(config, "- { name: "+f.Name+",") {
			t.Errorf("there is no switch for the setting %s", f.Name)
		}
	}
	known := reflect.TypeFor[gotail.Config]()
	for _, name := range headings(t, "reference/configuration.md") {
		if _, ok := known.FieldByName(name); !ok {
			t.Errorf("there is no setting %s", name)
		}
	}

	permissions := read(t, docs+"guides/permissions.md")
	for _, p := range rbac.AllPermissions() {
		if !strings.Contains(permissions, "`"+p.Key()+"`") && !strings.HasPrefix(p.Key(), "test:") {
			t.Errorf("the guide does not name the permission %s", p)
		}
	}

	names := headings(t, "reference/blocks.md")
	for _, b := range blocks.All() {
		if !slices.Contains(names, b.Type()) {
			t.Errorf("the blocks lack %s", b.Type())
		}
	}

	names = headings(t, "reference/page-types.md")
	for _, what := range []reflect.Type{reflect.TypeFor[*gotail.Request](), reflect.TypeFor[page.PageInterface]()} {
		for i := range what.NumMethod() {
			if name := what.Method(i).Name; name != "GetBasePage" && !slices.Contains(names, name) {
				t.Errorf("the page types lack %s", name)
			}
		}
	}

	names = headings(t, "reference/signals.md")
	source, err := parser.ParseFile(token.NewFileSet(), "../core/hooks/signals.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range source.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.IsExported() && !slices.Contains(names, fn.Name.Name) {
			t.Errorf("the signals lack %s", fn.Name.Name)
		}
	}

	scripts := read(t, docs+"reference/admin-scripts.md")
	for _, m := range regexp.MustCompile(`(?m)^  (register\w+|on|ready): `).FindAllStringSubmatch(read(t, "../frontend/src/extensions.tsx"), -1) {
		if !strings.Contains(scripts, "### "+m[1]+"\n") {
			t.Errorf("the admin scripts lack %s", m[1])
		}
	}
}
