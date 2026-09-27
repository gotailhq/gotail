package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTemplate builds a small template on disk, in the shape a project would
// keep one: a couple of files, one of them using the placeholders.
func writeTemplate(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"go.mod.tmpl":         "module [[Project]]\n\nrequire [[Framework]][[Replace]]\n",
		"main.go.tmpl":        "package main\n\nconst site = [[SiteNameQuoted]]\nconst key = [[SecretKeyQuoted]]\n",
		"templates/page.html": "<h1>[[SiteName]]</h1>",
	}
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// zipTemplate packs a template directory into a zip, the way a shared template
// would arrive.
func zipTemplate(t *testing.T, dir, zipPath string) {
	t.Helper()
	out, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestTemplateFromDirectory: a project's own template directory is walked and
// written, with the placeholders filled in.
func TestTemplateFromDirectory(t *testing.T) {
	templateDir := filepath.Join(t.TempDir(), "house-style")
	writeTemplate(t, templateDir)

	dest := filepath.Join(t.TempDir(), "acme")
	if err := runInit([]string{dest, "--site-name", "Acme", "--template", templateDir}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}

	goMod, err := os.ReadFile(filepath.Join(dest, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goMod), "module acme\n") {
		t.Errorf("the project's name did not reach go.mod:\n%s", goMod)
	}
	if strings.Contains(string(goMod), placeholderLeftover) {
		t.Errorf("a placeholder survived into go.mod:\n%s", goMod)
	}
	page, err := os.ReadFile(filepath.Join(dest, "templates", "page.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "<h1>Acme</h1>") {
		t.Errorf("the site's name did not reach the template: %s", page)
	}
	// Nothing from the built-in scaffold comes along: a template replaces it.
	if _, err := os.Stat(filepath.Join(dest, "static", "style.css")); err == nil {
		t.Error("the built-in scaffold's stylesheet came along with a custom template")
	}
}

// placeholderLeftover is any unfilled marker, for tests that check a file.
var placeholderLeftover = "[["

// TestTemplateFromZip: the same template, arriving as an archive.
func TestTemplateFromZip(t *testing.T) {
	templateDir := filepath.Join(t.TempDir(), "house-style")
	writeTemplate(t, templateDir)
	zipPath := filepath.Join(t.TempDir(), "template.zip")
	zipTemplate(t, templateDir, zipPath)

	dest := filepath.Join(t.TempDir(), "acme")
	if err := runInit([]string{dest, "--site-name", "Acme", "--template", zipPath}, nil); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(dest, "templates", "page.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "<h1>Acme</h1>") {
		t.Errorf("the site's name did not reach the template: %s", page)
	}
}

// TestClassifyTemplate: what kind of thing the --template value is. A GitHub
// reference is recognised by shape, so a mistyped URL is reported as a URL
// problem rather than as a missing file.
func TestClassifyTemplate(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(t.TempDir(), "t.zip")
	if err := os.WriteFile(zipPath, []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		want  templateSource
		where string
	}{
		{dir, templateDir, dir},
		{zipPath, templateZip, zipPath},
		{"./not-there-yet", templateDir, "./not-there-yet"},
		{"./not-there-yet.zip", templateZip, "./not-there-yet.zip"},
		{"acme/gotail-template", templateGitHub, "acme/gotail-template"},
		{"github.com/acme/gotail-template", templateGitHub, "acme/gotail-template"},
		{"https://github.com/acme/gotail-template", templateGitHub, "acme/gotail-template"},
		{"https://github.com/acme/gotail-template.git", templateGitHub, "acme/gotail-template"},
		{"git@github.com:acme/gotail-template.git", templateGitHub, "acme/gotail-template"},
		{"https://github.com/acme/gotail-template/tree/main/templates", templateGitHub, "acme/gotail-template/tree/main/templates"},
		{"https://gitlab.com/acme/tpl", templateDir, "https://gitlab.com/acme/tpl"},
	} {
		source, where := classifyTemplate(tc.value)
		if source != tc.want || where != tc.where {
			t.Errorf("classifyTemplate(%q) = %v %q, want %v %q", tc.value, source, where, tc.want, tc.where)
		}
	}
}

// TestSplitRepoRef: the ref and subdirectory a browser URL carries.
func TestSplitRepoRef(t *testing.T) {
	for _, tc := range []struct{ ref, owner, repo, revision, sub string }{
		{"acme/tpl", "acme", "tpl", "HEAD", ""},
		{"acme/tpl@v1.2", "acme", "tpl", "v1.2", ""},
		{"acme/tpl/tree/main/go", "acme", "tpl", "main", "go"},
		{"acme/tpl/tree/main/a/b", "acme", "tpl", "main", "a/b"},
		{"acme/tpl", "acme", "tpl", "HEAD", ""},
	} {
		owner, repo, revision, sub := splitRepoRef(tc.ref)
		if owner != tc.owner || repo != tc.repo || revision != tc.revision || sub != tc.sub {
			t.Errorf("splitRepoRef(%q) = %q %q %q %q, want %q %q %q %q",
				tc.ref, owner, repo, revision, sub, tc.owner, tc.repo, tc.revision, tc.sub)
		}
	}
}

// TestArchiveEntriesCannotEscape: a template is untrusted input. An entry that
// climbs out of the directory it is unpacked into is refused rather than written.
func TestArchiveEntriesCannotEscape(t *testing.T) {
	for _, name := range []string{
		"../escape.txt",
		"../../escape.txt",
		"a/../../escape.txt",
		"/absolute.txt",
	} {
		if _, err := safeJoin(t.TempDir(), name); err == nil {
			t.Errorf("safeJoin allowed %q", name)
		}
	}
	dir := t.TempDir()
	for _, name := range []string{"ok.txt", "sub/ok.txt", "./ok.txt"} {
		got, err := safeJoin(dir, name)
		if err != nil {
			t.Errorf("safeJoin refused %q: %v", name, err)
			continue
		}
		if !strings.HasPrefix(got, dir) {
			t.Errorf("safeJoin(%q) = %q, outside %q", name, got, dir)
		}
	}
}

// TestExtractTarGz: a GitHub tarball is one pass of gzip and tar, with the
// wrapper directory stripped so the template's paths start at its own root.
func TestExtractTarGz(t *testing.T) {
	var buf strings.Builder
	gz := gzip.NewWriter(&countingWriter{&buf})
	tw := tar.NewWriter(gz)
	// GitHub wraps everything in owner-repo-sha.
	for _, entry := range []struct {
		name string
		body string
	}{
		{"acme-tpl-abc123/go.mod.tmpl", "module [[Project]]\n"},
		{"acme-tpl-abc123/main.go.tmpl", "package main\n"},
	} {
		if err := tw.WriteHeader(&tar.Header{
			Name: entry.name, Mode: 0o644, Size: int64(len(entry.body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := extractTarGz(strings.NewReader(buf.String()), dir); err != nil {
		t.Fatalf("extractTarGz: %v", err)
	}
	root, err := stripArchiveRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(root) != "acme-tpl-abc123" {
		t.Errorf("the wrapper directory was not found: %s", root)
	}
	body, err := os.ReadFile(filepath.Join(root, "go.mod.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "[[Project]]") {
		t.Errorf("the template came out wrong: %s", body)
	}
}

// countingWriter is a strings.Builder that satisfies io.Writer for the test.
type countingWriter struct{ sb *strings.Builder }

func (c *countingWriter) Write(p []byte) (int, error) { return c.sb.Write(p) }
