package tests

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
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
	"gotail.org/core/cache"
	"gotail.org/core/media"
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
	router = regexp.MustCompile(`[{ ]for="([^"]+)"`)
	oneWay = regexp.MustCompile(`(?m)\{[^{}\n]*data-for="([^"]+)"\}$`)
	weight = regexp.MustCompile(`(?m)^weight: (\d+)$`)
	unused = regexp.MustCompile("In `([^`]+)`, the import of `([^`]+)` can go")
)

func (f fence) write(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(f.file))
	text, how, line := f.code, "", ""
	for _, word := range []string{"at the end", "above ", "below ", "in place of "} {
		if after, ok := strings.CutPrefix(f.at, word); ok {
			how, line = word, strings.TrimPrefix(after, "the line with ")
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
			indent := lines[i][:len(lines[i])-len(strings.TrimLeft(lines[i], "\t"))]
			for strings.HasSuffix(lines[i], "{\n") && lines[end-1] != indent+"}\n" { // the whole block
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
			if name := file.FindStringSubmatch(m[1]); name != nil && name[1][0] != '/' { // that one is the server's
				f := fence{from: page, file: name[1], code: m[2]}
				if at := place.FindStringSubmatch(m[1]); at != nil {
					f.at = strings.ReplaceAll(at[1], `\"`, `"`)
				}
				f.write(t, dir)
			}
		}
		for _, m := range unused.FindAllStringSubmatch(read(t, page), -1) {
			path := filepath.Join(dir, filepath.FromSlash(m[1]))
			with := read(t, path)
			if err := os.WriteFile(path, []byte(strings.Replace(with, "\t\""+m[2]+"\"\n", "", 1)), 0o644); err != nil {
				t.Fatal(err)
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
				if err := os.CopyFS(copied, os.DirFS("testdata/harbour")); err != nil { // vet does not see all that can go wrong
					t.Fatal(err)
				}
				goIn(t, copied, "test", "-run", "^TestOldAddresses", ".")
				follow(t, copied, r.name, docs+"start/install.md")
				return
			}
			goIn(t, copied, append([]string{"get"}, r.modules...)...)
			follow(t, copied, r.name, docs+"guides/api.md", docs+"guides/previews/index.md")
		})
	}
}

// The switch above an example shows one router or web server at a time, so every example needs
// all of them, and its page names the choice in the front matter. A page with parts for one way
// only needs some for the other one, too.
func TestExamplesForEveryChoice(t *testing.T) {
	choices := map[string][]string{}
	for _, m := range regexp.MustCompile(`"(\w+)" \(slice ("[^)]+")\)`).FindAllStringSubmatch(read(t, docs+"../layouts/_partials/choices.html"), -1) {
		choices[m[1]] = strings.Split(strings.Trim(m[2], `"`), `" "`)
	}
	var tested []string
	for _, r := range routers {
		tested = append(tested, r.name)
	}
	if !slices.Equal(tested, choices["router"]) {
		t.Errorf("the examples are tested for %v, and shown for %v", tested, choices["router"])
	}
	style := read(t, docs+"../assets/css/docs/7-choices.css")
	for name, all := range choices {
		for _, one := range all {
			if !strings.Contains(style, fmt.Sprintf(`html[data-%[1]s]:not([data-%[1]s="%[2]s"]) [data-for="%[2]s"]`, name, one)) {
				t.Errorf("the style sheet does not hide the examples for %s", one)
			}
		}
	}
	listed := regexp.MustCompile(`(?m)^choices: \[(.+)\]$`)
	examples := map[string]int{}
	pages, _ := filepath.Glob(docs + "*/*.md")
	folders, _ := filepath.Glob(docs + "*/*/index.md")
	for _, path := range append(pages, folders...) {
		text := read(t, path)
		var has, used []string
		check := func() {
			if has == nil {
				return
			}
			for name, all := range choices {
				if slices.Equal(has, all) {
					has, used = nil, append(used, name)
					examples[name]++
					return
				}
			}
			t.Errorf("%s: an example is only for %v", path, has)
			has = nil
		}
		end := 0
		for _, m := range fences.FindAllStringSubmatchIndex(text, -1) {
			if strings.TrimSpace(text[end:m[0]]) != "" {
				check()
			}
			end = m[1]
			if is := router.FindStringSubmatch(text[m[0]:m[4]]); is == nil {
				check()
			} else if len(has) == 0 || has[len(has)-1] != is[1] {
				has = append(has, is[1])
			}
		}
		check()
		for _, m := range oneWay.FindAllStringSubmatch(text, -1) {
			has = append(has, m[1])
		}
		slices.Sort(has)
		if has = slices.Compact(has); has != nil {
			if !slices.Equal(has, slices.Sorted(slices.Values(choices["way"]))) {
				t.Errorf("%s: it has parts only for %v", path, has)
			}
			used = append(used, "way")
			examples["way"]++
		}
		slices.Sort(used)
		var says []string
		if m := listed.FindStringSubmatch(text); m != nil {
			says = strings.Split(m[1], ", ")
			slices.Sort(says)
		}
		if used = slices.Compact(used); !slices.Equal(used, says) {
			t.Errorf("%s has choices %v in its front matter, and examples for %v", path, says, used)
		}
	}
	for name := range choices {
		if examples[name] == 0 {
			t.Errorf("there are no examples for a %s", name)
		}
	}
}

// What a search engine or a chat shows of a page is `meta` in its front matter.
func TestEveryPageSaysWhatItIsAbout(t *testing.T) {
	about := regexp.MustCompile(`(?m)^meta:\n  title: "?(.+?)"?\n  description: "?(.+?)"?$`)
	used := map[string]string{}
	err := filepath.WalkDir(docs, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".md" {
			return err
		}
		meta := about.FindStringSubmatch(read(t, path))
		if meta == nil {
			t.Errorf("%s has no meta with a title and a description", path)
			return nil
		}
		// Google cuts what is longer.
		title := meta[1]
		if path != filepath.Clean(docs+"_index.md") {
			title += " | GoTail CMS"
		}
		if n := len(title); n > 60 {
			t.Errorf("%s: a title of %d characters: %s", path, n, title)
		}
		if n := len(meta[2]); n < 110 || n > 155 {
			t.Errorf("%s: a description of %d characters", path, n)
		}
		for _, text := range meta[1:] {
			if used[text] != "" {
				t.Errorf("%s and %s say the same: %s", used[text], path, text)
			}
			used[text] = path
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) == 0 {
		t.Fatal("no page was looked at")
	}
}

// The last part of a chapter, "What you have now", is the only one without a drawing.
func TestEveryHeadlineHasItsDrawing(t *testing.T) {
	parts, drawings := regexp.MustCompile(`(?m)^## .+$`), regexp.MustCompile(`(?m)^things: \[(.+)\]$`)
	looked := 0
	err := filepath.WalkDir(docs, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".md" {
			return err
		}
		text := fences.ReplaceAllString(read(t, path), "")
		things := drawings.FindStringSubmatch(text)
		if things == nil {
			return nil
		}
		looked++
		headlines := slices.DeleteFunc(parts.FindAllString(text, -1), func(h string) bool { return h == "## What you have now" })
		if n := len(strings.Split(things[1], ", ")); n != len(headlines) {
			t.Errorf("%s has %d drawings for %d headlines", path, n, len(headlines))
		}
		return nil
	})
	if err != nil || looked == 0 {
		t.Fatalf("%d pages were looked at, %v", looked, err)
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

	// What a project can replace with a type of its own.
	sentences := regexp.MustCompile(`It has (\w+) methods: ([^.]+)`).FindAllStringSubmatch(read(t, docs+"guides/postgresql.md"), -1)
	for i, what := range []reflect.Type{reflect.TypeFor[media.StorageBackend](), reflect.TypeFor[cache.Cache]()} {
		said, there := strings.FieldsFunc(sentences[i][2], func(r rune) bool { return strings.ContainsRune("`, ", r) }), []string{"and"}
		for n := range what.NumMethod() {
			there = append(there, what.Method(n).Name)
		}
		slices.Sort(said)
		slices.Sort(there)
		if count := []string{"no", "one", "two", "three", "four", "five", "six"}[what.NumMethod()]; !slices.Equal(said, there) || sentences[i][1] != count {
			t.Errorf("%s has %s methods, %v: the guide says %s, %v", what, count, there, sentences[i][1], said)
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
	_, request, _ := strings.Cut(read(t, docs+"reference/page-types.md"), "\n## The request\n")
	request, _, _ = strings.Cut(request, "\n## ")
	for _, m := range regexp.MustCompile(`(?m)^### (.+)$`).FindAllStringSubmatch(request, -1) {
		for name := range strings.SplitSeq(m[1], ", ") {
			if _, ok := reflect.TypeFor[*gotail.Request]().MethodByName(name); !ok {
				t.Errorf("a request has no %s any more", name)
			}
		}
	}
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
	for _, m := range regexp.MustCompile(`(?m)^  (register\w+|on|ready): `).FindAllStringSubmatch(read(t, "../frontend/src/extensions.ts"), -1) {
		if !strings.Contains(scripts, "### "+m[1]+"\n") {
			t.Errorf("the admin scripts lack %s", m[1])
		}
	}
}
