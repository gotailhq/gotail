package site

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"reflect"
	"regexp"
	"runtime"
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
		`{{index .Tags 7}}`, `{{$x := .Author}}{{$x.Nmae}}`, `{{if .Author.Nmae}}{{end}}`, `{{range .Author.Nmae}}{{end}}`, `{{range .Tags}}{{.Name}}{{end}}`, `{{range .Tags}}{{range .}}{{end}}{{end}}`, `{{with .Title}}{{. "x"}}{{end}}`, `{{with .Author}}{{.Nmae}}{{end}}`,
		`{{.At.Bfore .At}}`, `{{.At.Before .At .At}}`, `{{.Title .At}}`, `{{.Author.Nmae .At}}`, `{{.Title | fails}}`, `{{fails .Title}}`, `{{lt .Title 5}}`, `{{template "other" .Author.Nmae}}{{define "other"}}{{end}}`,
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
				empty.adapt(one.Tree, "story.html", text)
			}
			_, err := (&pageSet{tmpl: set}).render(t.Context(), data)
			if err == nil || withoutNode(err) != withoutNode(want) || strings.Contains(err.Error(), "_gotail") || strings.Contains(err.Error(), "$html") {
				t.Errorf("%s:\n%v, want\n%v", text, err, want)
			}
		}
	}
}

type category struct {
	Name   string
	Parent *category
}

// An editor makes A the parent of B, and some day B the parent of A.
func TestATemplateThatCallsItselfComesToAnEnd(t *testing.T) {
	text := `{{define "way"}}{{with .Parent}}{{template "way" .}} / {{end}}{{.Name}}{{end}}{{template "way" .}}`
	empty := empties{}
	set := template.Must(template.New("t").Funcs(empty.funcs()).Parse(text))
	for _, one := range set.Templates() {
		empty.adapt(one.Tree, "t", text)
	}
	show := func(c *category) (string, error) {
		out, err := (&pageSet{tmpl: set}).render(t.Context(), c)
		return string(out), err
	}
	deep, want := &category{Name: "0"}, "0"
	for i := range 100 {
		deep, want = &category{Name: fmt.Sprint(i + 1), Parent: deep}, want+fmt.Sprint(" / ", i+1)
	}
	if got, err := show(deep); err != nil || got != want {
		t.Errorf("a hundred levels are %q, %v", got, err)
	}
	a, b := &category{Name: "A"}, &category{Name: "B"}
	a.Parent, b.Parent = b, a
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := show(a)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "at <{{template}}>: the templates use each other without an end") {
		t.Errorf("a circle is %.300v", err)
	}
	if used := (after.StackInuse - min(before.StackInuse, after.StackInuse)) >> 20; used > 50 {
		t.Errorf("a circle takes %d MB", used)
	}
}

type voyage struct {
	Date  time.Time
	Until *time.Time
	Price *float64
	Note  *string
	Next  *voyage
}

func (v *voyage) Euro(n float64) string          { return fmt.Sprintf("%.2f €", n) }
func (v voyage) Quote(text string) string        { return "“" + text + "”" }
func (v voyage) Sum(first int, more ...int) int  { return first + len(more) }
func (v voyage) Stop(why string) (string, error) { return "", errors.New("no ferry") }
func (v voyage) Bold(note string) template.HTML  { return template.HTML("<b>" + note + "</b>") }
func (v voyage) Silent(string)                   {}
func (v voyage) In(l look, at time.Time) string  { return string(l) + at.Format(" 2006") }
func (v voyage) Loud(on loud, note string) string {
	return fmt.Sprint(bool(on), note)
}

type (
	look string
	loud bool
)

// run gives a template to Go, or to Go after we have changed it.
func run(text string, data any, isOurs bool) (string, error) {
	funcs := template.FuncMap{"html": func(s string) template.HTML { return template.HTML(s) }}
	set, empty := template.New("t").Funcs(funcs), empties{project: funcs}
	if isOurs {
		set.Funcs(empty.funcs())
	}
	set = template.Must(set.Parse(text))
	if isOurs {
		empty.adapt(set.Tree, "t", text)
	}
	return execute(set, data, isOurs)
}

func execute(set *template.Template, data any, isOurs bool) (string, error) {
	if isOurs {
		out, err := (&pageSet{tmpl: set}).render(context.Background(), data)
		return string(out), err
	}
	var out bytes.Buffer
	err := set.Execute(&out, data)
	return out.String(), err
}

// Whoever saves a form with a switch that is off has said no.
func TestAnOptionalSwitch(t *testing.T) {
	type sale struct {
		IsSold *bool
		Note   *string
		Any    any
	}
	text := `{{if .IsSold}}sold{{else if .Note}}{{.Note}}{{else}}free{{end}} {{not .IsSold}} {{if and .IsSold .Note}}both{{end}} {{if or .IsSold .Note}}one{{end}} {{if .Any}}any{{end}} {{if $x := .IsSold}}{{$x}}{{end}} {{with .IsSold}}{{.}}{{else with .Note}}{{.}}{{else}}no{{end}}`
	for want, data := range map[string]sale{
		"sold false both one any true true": {new(true), new("Fog"), new(true)},
		"Fog true  one   Fog":               {new(false), new("Fog"), new(false)},
		"free true     no":                  {new(false), nil, nil},
		"free true   any  no":               {nil, nil, 1},
	} {
		if got, err := run(text, data, true); err != nil || got != want {
			t.Errorf("%+v gives %q, %v, want %q", data, got, err, want)
		}
	}
}

// An optional field can be compared like any other. Go would compare its pointer.
func TestOptionalFieldsAreCompared(t *testing.T) {
	at := time.Date(2026, 12, 29, 8, 5, 0, 0, time.UTC)
	full, empty := &voyage{Date: at, Until: new(at), Price: new(2.5), Note: new("Fog")}, &voyage{Date: at}
	for text, want := range map[string][2]string{
		`{{eq .Note "Fog"}} {{ne .Note "Fog"}}`:                           {"true false", "false true"},
		`{{with .Note}}{{if eq . "Rain" "Fog"}}one of them{{end}}{{end}}`: {"one of them", ""},
		`{{.Note | eq "Fog"}} {{eq "Fog" .Note}} {{eq .Note nil}}`:        {"true true false", "false false true"},
		`{{if and .Note (eq .Note "Fog")}}foggy{{end}}`:                   {"foggy", ""},
		`{{gt .Price 2.0}} {{le .Price 2.0}} {{2.0 | lt .Price}}`:         {"true false false", "false false false"},
		`{{if gt .Until.Year 2025}}soon{{end}} {{.Until.Year | ge 3000}}`: {"soon true", " false"},
		`{{lt .Date.Year 2027}} {{gt 3 2}} {{ge (len "ab") 2}}`:           {"true true true", "true true true"},
		`{{lt "a" "b"}} {{eq .Date $.Date}}`:                              {"true true", "true true"},
	} {
		for i, data := range []*voyage{full, empty} {
			if got, err := run(text, data, true); err != nil || got != want[i] {
				t.Errorf("%s gives %q, %v, want %q", text, got, err, want[i])
			}
		}
	}
	if _, err := run(`{{gt .Note 3}}`, full, true); err == nil || !strings.Contains(err.Error(), "error calling gt: incompatible types for comparison: string and int") {
		t.Errorf("a text that is compared with a number says %v", err)
	}
}

// An editor leaves an optional field empty, and the template gives it to a method.
func TestAMethodGetsAlongWithAnEmptyField(t *testing.T) {
	at := time.Date(2026, 12, 29, 8, 5, 0, 0, time.UTC)
	full := &voyage{Date: at, Until: new(at.Add(time.Hour)), Price: new(2.5), Note: new("Fog"), Next: &voyage{Date: at}}
	for text, want := range map[string]string{
		`{{if .Date.Before .Until}}until later{{end}}`: "",
		`{{.Euro .Price}}`:      "",
		`{{.Quote .Note}}`:      "“”",
		`{{.Note | .Quote}}`:    "“”",
		`{{.Next.Quote .Note}}`: "",
		`{{$u := .Until}}{{if .Date.Before $u}}later{{end}}`: "",
		`{{$v := .}}{{$v.Quote .Note | printf "%s!"}}`:       "“”!",
		`{{with .Note}}{{$.Quote .}}{{else}}none{{end}}`:     "none",
		`{{.Bold .Note}}`:                                       "<b></b>",
		`{{.Sum 1 2 3}} {{.Sum (len "ab")}}`:                    "3 2",
		`{{(.Date.AddDate 0 0 (len "ab")).Format "2 January"}}`: "31 December",
		`{{.Note | html}}`:                                      "",
		`{{.In "long" .Date}}`:                                  "long 2026",
		`{{.Loud true .Note}}`:                                  "true",
		`{{$ := .Date}}{{$.Year}}`:                              "2026",
		`{{$ = .Date}}{{with .Date}}{{$.Year}}{{end}}`:          "2026",
		`{{with $ := .Date}}{{$.Year}}{{end}}`:                  "2026",
	} {
		inGo, err := run(text, full, false)
		if err != nil {
			t.Fatalf("%s is wrong in Go: %v", text, err)
		}
		if got, err := run(text, full, true); err != nil || got != inGo {
			t.Errorf("%s gives %q, %v, and in Go %q", text, got, err, inGo)
		}
		if got, err := run(text, &voyage{Date: at}, true); err != nil || got != want {
			t.Errorf("%s of empty fields gives %q, %v, want %q", text, got, err, want)
		}
	}
	for text, want := range map[string]string{
		`{{.Stop .Note}}`:              `at <.Stop .Note>: error calling Stop: no ferry`,
		`{{.Euro .Note}}`:              `at <.Euro .Note>: error calling Euro: wrong type for value; expected float64; got *string`,
		`{{.Silent .Note}}`:            `at <.Silent .Note>: can't call method/function "Silent" with 0 results`,
		`{{.Next.Stop (print .Note)}}`: `at <.Next.Stop (print .Note)>: error calling Stop: no ferry`,
	} {
		if _, err := run(text, full, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s says %v, want %s", text, err, want)
		}
	}
}

// grade is a number with a name, as a menu can have it.
type grade int

func (g grade) String() string { return fmt.Sprintf("Grade %d", int(g)) }

func TestAnOptionalNumberWithAName(t *testing.T) {
	type race struct{ Best, Last *grade }
	for text, want := range map[string]string{
		`{{.Best}}, {{print .Best}}, {{printf "%s" .Best}}, {{.Best | printf "%02d"}}`: "Grade 2, Grade 2, Grade 2, 02",
		`{{.Last}}{{printf "%d" .Last}}`:                                               "",
	} {
		if got, err := run(text, race{Best: new(grade(2))}, true); err != nil || got != want {
			t.Errorf("%s gives %q, %v, want %q", text, got, err, want)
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
			empty.adapt(set.Tree, "t", text)
		}
		return execute(set, data, isOurs)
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

func TestTheDataMayBeAValue(t *testing.T) {
	if got, err := run(`{{.Date.Year}}{{with .Date}} {{$.Date.Year}}{{end}}`, reflect.ValueOf(&voyage{Date: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}), true); err != nil || got != "2026 2026" {
		t.Errorf("it gives %q, %v", got, err)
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
		empty.adapt(set.Tree, "t", text)
		_, err := (&pageSet{tmpl: set}).render(t.Context(), map[string]any{"text": "Fog", "box": map[string]any{"a": 1}})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "_gotail") {
			t.Errorf("%s: %v, want %s", text, err, want)
		}
	}
}
