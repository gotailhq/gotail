package site

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Go makes a copy of a template that stands in a title or in an attribute, and such a copy has no text of its own in which a line could be found.
func TestAnErrorNamesTheSamePlaceAsGo(t *testing.T) {
	type author struct{ Name string }
	data := struct {
		Title  string
		Author *author
		Tags   []string
		At     time.Time
	}{"Ferry", &author{"Ada"}, []string{"a"}, time.Date(2026, 12, 29, 8, 5, 0, 0, time.UTC)}
	funcs := template.FuncMap{"fails": func(string) (string, error) { return "", fmt.Errorf("the tide is out") }}
	withoutNode := func(err error) string {
		return regexp.MustCompile(` at <.*?>:`).ReplaceAllString(place.ReplaceAllString(err.Error(), ""), "")
	}
	for _, wrong := range []string{
		`{{.Author.Nmae}}`, `{{.Title}} - {{.Author.Nmae}}`, "\n\n  {{.Author.Nmae}}", `{{.Nope}}`, `{{.Nope.Name}}`, `{{.At.Fromat "2006"}}`, `{{.At.Format}}`,
		`{{index .Tags 7}}`, `{{$x := .Author}}{{$x.Nmae}}`, `{{if .Author.Nmae}}{{end}}`, `{{range .Author.Nmae}}{{end}}`, `{{range .Tags}}{{.Name}}{{end}}`, `{{with .Author}}{{.Nmae}}{{end}}`,
		`{{.Title | fails}}`, `{{fails .Title}}`, `{{lt .Title 5}}`, `{{template "other" .Author.Nmae}}{{define "other"}}{{end}}`,
	} {
		for _, text := range []string{"%s", "<title>{{block \"title\" .}}%s{{end}}</title>", "<h1>\n<a href=\"{{template \"x\" .}}\">x</a>{{define \"x\"}}%s{{end}}"} {
			text = fmt.Sprintf(text, wrong)
			if strings.Count(text, "define") > 1 || strings.Contains(text, "block") && strings.Contains(text, "define") {
				continue // Go has no templates inside of others
			}
			own := template.Must(template.New("story.html").Funcs(funcs).Parse(text))
			want := own.Execute(io.Discard, data)
			if want == nil {
				t.Fatalf("%s is right", text)
			}
			empty := empties{project: funcs}
			set := template.Must(template.New("story.html").Funcs(funcs).Funcs(empty.funcs()).Parse(text))
			for _, one := range set.Templates() {
				empty.in("story.html", text).change(one.Tree.Root)
			}
			_, err := (&pageSet{tmpl: set}).render(data)
			if err == nil || withoutNode(err) != withoutNode(want) || strings.Contains(err.Error(), "_gotail") || strings.Contains(err.Error(), "$html") {
				t.Errorf("%s:\n%v, want\n%v", text, err, want)
			}
		}
	}
}

type parcel struct{ Sender string }

func (p *parcel) String() string { return "from " + p.Sender }

// A function of the project gets the same as from Go's own templates, whatever stands in the template.
func TestCarefulFunctionsGetWhatGoGivesThem(t *testing.T) {
	name, seats, price, at := "Quay", 3, 2.5, time.Date(2026, 12, 29, 8, 5, 0, 0, time.UTC)
	data := map[string]any{
		"name": name, "namePointer": &name, "seats": seats, "seatsPointer": &seats, "number": int64(7), "id": uint(9), "price": price, "pricePointer": &price,
		"open": true, "at": at, "atPointer": &at, "tags": []string{"a", "b"}, "html": template.HTML("<b>1</b>"), "parcel": &parcel{"Ada"}, "plain": parcel{"Yann"},
		"any": any("Quay"), "map": map[string]int{"a": 1},
	}
	show := func(v any) string { return fmt.Sprintf("%T %v", v, v) }
	funcs := template.FuncMap{
		"text": func(s string) string { return show(s) }, "html_": func(s template.HTML) string { return show(s) }, "int": func(n int) string { return show(n) },
		"int64": func(n int64) string { return show(n) }, "uint": func(n uint) string { return show(n) }, "float": func(n float64) string { return show(n) },
		"small": func(n float32) string { return show(n) }, "bool": func(b bool) string { return show(b) }, "time": func(t time.Time) string { return show(t) },
		"timePointer": func(t *time.Time) string { return show(*t) }, "any": func(v any) string { return fmt.Sprintf("%T", v) }, "list": func(s []string) string { return show(s) },
		"many": func(first string, rest ...int) string { return show(first) + show(rest) }, "stringer": func(s fmt.Stringer) string { return s.String() },
		"value": func(v reflect.Value) string { return v.String() }, "none": func() string { return "none" }, "fails": func(s string) (string, error) { return "", fmt.Errorf("no %s", s) },
		"parcel": func(p *parcel) string { return p.Sender }, "map": func(m map[string]int) string { return show(m) },
	}
	args := []string{"", `"<i>"`, "5", "-5", "2.5", "true", "nil", "'a'", `"x" 1 2`, `"x" 1 2.5`, `(print "x")`, `(len "xyz")`}
	for field := range data {
		args = append(args, "."+field)
	}
	run := func(text string, isOurs bool) (string, error) {
		set := template.New("t").Funcs(funcs)
		empty := empties{project: funcs}
		if isOurs {
			set.Funcs(empty.funcs())
		}
		set, err := set.Parse(text)
		if err != nil {
			return "", err
		}
		if isOurs {
			empty.in("t", text).change(set.Tree.Root)
		}
		var out bytes.Buffer
		err = set.Execute(&out, data)
		return out.String(), err
	}
	right := 0
	for fn := range funcs {
		for _, arg := range args {
			for _, text := range []string{"{{" + fn + " " + arg + "}}", "{{" + arg + " | " + fn + "}}"} {
				want, err := run(text, false)
				if err != nil {
					continue
				}
				right++
				if got, err := run(text, true); err != nil || got != want {
					t.Errorf("%s gives %q, %v, and in Go %q", text, got, err, want)
				}
			}
		}
	}
	if right < 100 {
		t.Errorf("only %d lines are right in Go", right)
	}
}

func TestAnErrorNamesWhatStandsInTheTemplate(t *testing.T) {
	funcs := template.FuncMap{"shout": strings.ToUpper, "fails": func(string) (string, error) { return "", fmt.Errorf("the tide is out") }}
	for text, want := range map[string]string{
		`{{.txet}}`:                            `at <.txet>: map has no entry for key "txet"`,
		`{{$.txet | html}}`:                    `at <$.txet>: map has no entry for key "txet"`,
		`{{shout .box.txet}}`:                  `at <.box.txet>: map has no entry for key "txet"`,
		`{{with .box}}{{.a.b}}{{end}}`:         `at <.a.b>: can't evaluate field b in type int`,
		`{{fails "x (y)"}}`:                    `at <fails "x (y)">: error calling fails: the tide is out`,
		`{{(fails .text) | printf "%s %d" 1}}`: `at <fails .text>: error calling fails: the tide is out`,
		`{{shout 1}}`:                          `at <shout 1>: error calling shout: wrong type for value; expected string; got int`,
		`{{shout .text .text}}`:                `at <shout .text .text>: error calling shout: wrong number of args: want 1 got 2`,
	} {
		empty := empties{project: funcs, isBlock: true}
		set := template.Must(template.New("t").Funcs(empty.funcs()).Parse(text))
		empty.in("t", text).change(set.Tree.Root)
		_, err := (&pageSet{tmpl: set}).render(map[string]any{"text": "Fog", "box": map[string]any{"a": 1}})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "_gotail") {
			t.Errorf("%s: %v, want %s", text, err, want)
		}
	}
}
