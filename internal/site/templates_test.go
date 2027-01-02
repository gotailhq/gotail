package site

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type templateDir struct {
	t   *testing.T
	dir string
	h   *Handler
}

func newTemplateDir(t *testing.T, files map[string]string) *templateDir {
	t.Helper()
	d := &templateDir{t: t, dir: t.TempDir(), h: &Handler{}}
	for name, body := range files {
		d.write(name, body)
	}
	return d
}

func (d *templateDir) write(name, body string) {
	d.t.Helper()
	path := filepath.Join(d.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		d.t.Fatal(err)
	}
}

func (d *templateDir) render(name string, data any) (string, error) {
	set, err := d.h.pageTemplate(filepath.Join(d.dir, filepath.FromSlash(name)))
	if err != nil {
		return "", err
	}
	body, err := set.render(context.Background(), data)
	return string(body), err
}

func TestTemplatesFindTheirPartials(t *testing.T) {
	const layout = `({{block "content" .}}empty{{end}})`
	for _, tc := range []struct {
		what  string
		files map[string]string
		want  string
	}{
		{"inside a define", map[string]string{
			"page.html": `{{define "content"}}{{template "card.html" .}}{{end}}{{template "layout.html" .}}`,
			"card.html": `card`,
		}, "(card)"},
		{"inside if and range", map[string]string{
			"page.html": `{{define "content"}}{{if .}}{{range .}}{{template "row.html" .}}{{else}}{{template "none.html"}}{{end}}{{end}}{{end}}{{template "layout.html" .}}`,
			"row.html":  `[{{.}}]`,
			"none.html": `none`,
		}, "([a][b])"},
		{"two at the top level", map[string]string{
			"page.html": `{{template "a.html"}}{{template "b.html"}}`,
			"a.html":    `A`,
			"b.html":    `B`,
		}, "AB"},
		{"a layout chosen by a condition", map[string]string{
			"page.html": `{{define "content"}}x{{end}}{{if .}}{{template "layout.html" .}}{{end}}`,
		}, "(x)"},
		{"a partial that uses another", map[string]string{
			"page.html": `{{template "a.html"}}`,
			"a.html":    `A{{template "b.html"}}`,
			"b.html":    `B`,
		}, "AB"},
		{"in a subdirectory", map[string]string{
			"page.html":          `{{template "partials/a.html"}}`,
			"partials/a.html":    `A{{template "b.html"}}`,
			"partials/b.html":    `B`,
			"partials/deep.html": `not used`,
		}, "AB"},
		{"a partial that calls itself", map[string]string{
			"page.html": `{{template "tree.html" .}}`,
			"tree.html": `{{len .}}{{with slice . 1}}{{if .}}{{template "tree.html" .}}{{end}}{{end}}`,
		}, "21"},
		{"a block of the layout used by the page", map[string]string{
			"page.html":    `{{define "content"}}{{template "button"}}{{end}}{{template "layout2.html" .}}`,
			"layout2.html": `{{define "button"}}button{{end}}` + layout,
		}, "(button)"},
	} {
		tc.files["layout.html"] = layout
		d := newTemplateDir(t, tc.files)
		got, err := d.render("page.html", []string{"a", "b"})
		if err != nil || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.what, got, err, tc.want)
		}
	}
}

func TestAnEditedTemplateIsReadAgain(t *testing.T) {
	d := newTemplateDir(t, map[string]string{
		"page.html":   `{{define "content"}}{{template "card.html" .}}{{end}}{{template "layout.html" .}}`,
		"layout.html": `({{block "content" .}}{{end}})`,
	})
	if _, err := d.render("page.html", nil); err == nil || !strings.Contains(err.Error(), "card.html") {
		t.Errorf("error = %v, want one that names the missing card.html", err)
	}
	d.write("card.html", "one")
	if got, err := d.render("page.html", nil); got != "(one)" {
		t.Errorf("after adding the partial: %q, %v", got, err)
	}
	stamp := func() string {
		set, err := d.h.pageTemplate(filepath.Join(d.dir, "page.html"))
		if err != nil {
			t.Fatal(err)
		}
		return set.stamp
	}
	before := stamp()
	if again := stamp(); again != before {
		t.Error("the stamp changed without an edit")
	}
	d.write("layout.html", `[{{block "content" .}}{{end}}]`)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(d.dir, "layout.html"), later, later); err != nil {
		t.Fatal(err)
	}
	if got, err := d.render("page.html", nil); got != "[one]" {
		t.Errorf("after editing the layout: %q, %v", got, err)
	}
	if stamp() == before {
		t.Error("rendered pages would be reused after the layout was edited")
	}
	d.write("layout.html", `{{if}}`)
	if _, err := d.render("page.html", nil); err == nil || !strings.Contains(err.Error(), "layout.html") {
		t.Errorf("error = %v, want one that names the broken layout.html", err)
	}
}
