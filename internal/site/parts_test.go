package site

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type nameOnly string

func (nameOnly) TemplatePath() string { return "templates/author.html" }

func TestAnEditedSnippetTemplateRendersPagesAnew(t *testing.T) {
	defer func(age time.Duration) { maxPartsAge = age }(maxPartsAge)
	maxPartsAge = 0
	t.Chdir(t.TempDir())
	h, file := &Handler{}, filepath.Join("templates", "author.html")
	stamps, minute := map[string]bool{}, 0
	for _, step := range []struct {
		template, want string
		found, fails   bool
	}{
		{template: "", want: ""},
		{template: `<b>{{.}}</b>`, want: "<b>A&amp;B</b>", found: true},
		{template: `<i>{{.}}</i>`, want: "<i>A&amp;B</i>", found: true},
		{template: `{{.Name}}`, found: true, fails: true},
	} {
		if step.template != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(step.template), 0o644); err != nil {
				t.Fatal(err)
			}
			minute++
			at := time.Now().Add(time.Duration(minute) * time.Minute)
			if err := os.Chtimes(file, at, at); err != nil {
				t.Fatal(err)
			}
		}
		out, found, err := h.RenderSnippet(t.Context(), nameOnly("A&B"))
		if string(out) != step.want || found != step.found || (err != nil) != step.fails {
			t.Errorf("%q gives %q, %v, %v", step.template, out, found, err)
		}
		if stamp := h.partsStamp(); stamps[stamp] {
			t.Errorf("%q: pages from before would be shown", step.template)
		} else {
			stamps[stamp] = true
		}
	}
}
